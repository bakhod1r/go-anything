package cfam

import (
	"regexp"
	"strings"
)

// rsInfo is what a Rust function needs beyond the shared cfunc: the Rust text
// of its signature (the bridge writes functions with the same signature) and
// how its errors are shaped.
type rsInfo struct {
	paramTexts []string // the type of each parameter as written, in order
	retText    string   // the return type as written, "" for ()
	isResult   bool     // the result is Result<T, E>
	errType    string   // E as written
	variants   []rsVariant
	hasEnum    bool // the unit declares E as an enum
}

// rsVariant is one variant of an error enum. payload is "" for a unit
// variant, "String" for a single String or &str field, and "other" otherwise.
type rsVariant struct {
	name    string
	payload string
}

var rustInts = map[string]string{
	"i8": "int8_t", "i16": "int16_t", "i32": "int32_t", "i64": "int64_t", "isize": "ptrdiff_t",
	"u8": "uint8_t", "u16": "uint16_t", "u32": "uint32_t", "u64": "uint64_t", "usize": "size_t",
}

var rustFloats = map[string]string{"f32": "float", "f64": "double"}

var (
	pubFnRE   = regexp.MustCompile(`\bpub\s+((?:(?:const|async|unsafe|extern(?:\s+"[^"]*")?)\s+)*)fn\s+([A-Za-z_]\w*)\s*(<)?`)
	rsErrRE   = regexp.MustCompile(`\bErr\s*\(\s*(?:[A-Za-z_]\w*::)*([A-Z]\w*)`)
	rsPanicRE = regexp.MustCompile(`\b(?:panic|unreachable|todo|unimplemented)!\s*[({]|\.unwrap\(\)|\.expect\(|\bassert(?:_eq|_ne)?!\s*[({]`)
	rsPrintRE = regexp.MustCompile(`\bprintln!|\bprint!`)
	rsStrErr  = regexp.MustCompile(`\bErr\s*\(\s*(?:"|format!|String::|[a-z_]+\.to_string\(\))`)
)

// parseRustUnit finds the public free functions of a Rust source file.
func parseRustUnit(orig string) []cfunc {
	stripped := stripSource(orig, true)
	depth := make([]int, len(stripped)+1)
	d := 0
	for i := 0; i < len(stripped); i++ {
		depth[i] = d
		switch stripped[i] {
		case '{':
			d++
		case '}':
			d--
		}
	}
	enums := parseEnums(stripped)
	var funcs []cfunc
	for _, m := range pubFnRE.FindAllStringSubmatchIndex(stripped, -1) {
		if depth[m[0]] != 0 {
			continue // inside an impl, a trait or a nested module
		}
		quals, name := stripped[m[2]:m[3]], stripped[m[4]:m[5]]
		f := cfunc{name: name, line: 1 + strings.Count(orig[:m[0]], "\n")}
		if m[6] >= 0 {
			f.reason = "is generic"
			funcs = append(funcs, f)
			continue
		}
		open := m[1] + strings.IndexByte(stripped[m[1]:], '(')
		if open < m[1] || stripped[open] != '(' {
			continue
		}
		closeP := matchParenAt(stripped, open)
		if closeP < 0 {
			continue
		}
		// the signature after the parameters, up to the body
		rest := stripped[closeP+1:]
		bodyAt := strings.IndexByte(rest, '{')
		if bodyAt < 0 {
			continue
		}
		sig := strings.TrimSpace(rest[:bodyAt])
		sig = strings.TrimSpace(strings.SplitN(sig, " where ", 2)[0])
		retText := ""
		if after, ok := strings.CutPrefix(sig, "->"); ok {
			retText = strings.TrimSpace(after)
		}
		bodyStart := closeP + 1 + bodyAt
		bodyEnd := matchBrace(stripped, bodyStart)
		f.body = orig[bodyStart:min(bodyEnd, len(orig))]
		if strings.TrimSpace(quals) != "" && f.reason == "" {
			f.reason = "is declared " + strings.Join(strings.Fields(quals), " ")
		}
		info := &rsInfo{retText: retText}
		f.rs = info
		f.params = parseRustParams(&f, stripped[open+1:closeP])
		classifyRustReturn(&f, retText, enums)
		analyzeRustBody(&f)
		funcs = append(funcs, f)
	}
	return funcs
}

func matchParenAt(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

var enumRE = regexp.MustCompile(`\benum\s+([A-Za-z_]\w*)\s*\{`)

// parseEnums reads the enums declared at the top level of the file.
func parseEnums(src string) map[string][]rsVariant {
	out := map[string][]rsVariant{}
	for _, m := range enumRE.FindAllStringSubmatchIndex(src, -1) {
		end := matchBrace(src, m[1]-1)
		body := src[m[1] : end-1]
		var vs []rsVariant
		for _, piece := range splitParams(body) {
			piece = strings.TrimSpace(piece)
			piece = strings.TrimSpace(regexp.MustCompile(`#\[[^\]]*\]`).ReplaceAllString(piece, ""))
			if piece == "" {
				continue
			}
			vm := regexp.MustCompile(`^([A-Za-z_]\w*)\s*(.*)$`).FindStringSubmatch(piece)
			if vm == nil {
				continue
			}
			v := rsVariant{name: vm[1]}
			switch rest := strings.TrimSpace(vm[2]); {
			case rest == "" || strings.HasPrefix(rest, "="):
			case regexp.MustCompile(`^\(\s*(String|&str|&'static str)\s*\)$`).MatchString(rest):
				v.payload = "String"
			default:
				v.payload = "other"
			}
			vs = append(vs, v)
		}
		out[src[m[2]:m[3]]] = vs
	}
	return out
}

func parseRustParams(f *cfunc, list string) []cparam {
	var out []cparam
	for _, piece := range splitParams(strings.TrimSpace(list)) {
		piece = strings.TrimSpace(piece)
		if piece == "" {
			continue
		}
		name, typ, ok := strings.Cut(piece, ":")
		if !ok {
			f.reason = firstNonEmpty(f.reason, "takes self: only free functions are supported")
			continue
		}
		name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "mut "))
		typ = strings.TrimSpace(typ)
		f.rs.paramTexts = append(f.rs.paramTexts, typ)
		t := parseRustType(typ, false)
		out = append(out, cparam{name: name, t: t})
		if t.kind == kUnsupported && f.reason == "" {
			f.reason = t.reason
		}
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

var (
	sliceRE  = regexp.MustCompile(`^&\s*(?:'\w+\s+)?\[\s*(.+?)\s*\]$`)
	vecRE    = regexp.MustCompile(`^&?\s*(?:'\w+\s+)?Vec<\s*(.+?)\s*>$`)
	optionRE = regexp.MustCompile(`^Option<\s*(.+?)\s*>$`)
	resultRE = regexp.MustCompile(`^Result<\s*(.+)\s*>$`)
	strRefRE = regexp.MustCompile(`^&\s*(?:'\w+\s+)?str$`)
)

// parseRustType classifies a Rust type. result says the type is a return type.
func parseRustType(text string, result bool) ctype {
	t := strings.TrimSpace(text)
	res := ctype{text: t}
	switch {
	case t == "()" || t == "":
		res.kind = kVoid
		return res
	case strings.HasPrefix(t, "&mut") || strings.HasPrefix(t, "&'") && strings.Contains(t, "mut "):
		return unsupported(res, "takes a mutable reference")
	case t == "String" || strRefRE.MatchString(t):
		res.kind = kStdStr
		return res
	case t == "bool":
		res.kind, res.base = kBool, "bool"
		return res
	case rustInts[t] != "":
		res.kind, res.base, res.rname = kInt, rustInts[t], t
		return res
	case rustFloats[t] != "":
		res.kind, res.base, res.rname = kFloat, rustFloats[t], t
		return res
	}
	if m := optionRE.FindStringSubmatch(t); m != nil {
		if !result {
			return unsupported(res, "takes an Option parameter")
		}
		inner := parseRustType(m[1], false)
		switch inner.kind { //nolint:exhaustive // only scalars can be optional
		case kInt, kFloat, kBool:
			res.kind, res.elem, res.base, res.rname = kOption, inner.kind, inner.base, inner.rname
			return res
		}
		return unsupported(res, "returns an Option of an unsupported type")
	}
	if m := sliceRE.FindStringSubmatch(t); m != nil {
		return rustVector(res, m[1])
	}
	if m := vecRE.FindStringSubmatch(t); m != nil {
		return rustVector(res, m[1])
	}
	return unsupported(res, "uses the unsupported type "+t)
}

func rustVector(res ctype, inner string) ctype {
	et := parseRustType(inner, false)
	switch et.kind {
	case kInt, kFloat, kBool:
		res.kind, res.elem, res.base, res.rname = kVector, et.kind, et.base, et.rname
	case kStdStr:
		res.kind, res.elem = kVector, kString
	default:
		return unsupported(res, "a list of an unsupported element type")
	}
	return res
}

// classifyRustReturn sets f.ret from the return type text, looking through Result.
func classifyRustReturn(f *cfunc, text string, enums map[string][]rsVariant) {
	if m := resultRE.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
		parts := splitParams(m[1])
		if len(parts) == 2 {
			f.rs.isResult = true
			f.rs.errType = strings.TrimSpace(parts[1])
			if vs, ok := enums[f.rs.errType]; ok {
				f.rs.variants, f.rs.hasEnum = vs, true
			}
			f.ret = parseRustType(parts[0], true)
			return
		}
		f.ret = unsupported(ctype{text: text}, "returns a Result with an alias error type")
		return
	}
	f.ret = parseRustType(text, true)
}

func analyzeRustBody(f *cfunc) {
	f.prints = rsPrintRE.MatchString(f.body)
	seen := map[string]bool{}
	for _, m := range rsErrRE.FindAllStringSubmatch(f.body, -1) {
		if !seen[m[1]] && f.rs.isResult && f.rs.hasEnum {
			seen[m[1]] = true
			f.throws = append(f.throws, m[1])
		}
	}
	if f.rs.isResult && f.rs.errType == "String" && rsStrErr.MatchString(f.body) {
		f.throws = append(f.throws, "String")
	}
	if rsPanicRE.MatchString(f.body) {
		f.throws = append(f.throws, "panic")
	}
	if f.reason == "" && regexp.MustCompile(`\bstd::env::var|\benv::var`).MatchString(f.body) {
		f.reason = "reads the environment (env::var)"
	}
}
