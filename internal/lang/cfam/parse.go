package cfam

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/bakhod1r/go-anything/internal/manifest"
)

// kind says how a parameter or result crosses between JSON and C.
type kind int

const (
	kInt kind = iota
	kFloat
	kBool
	kString // const char *
	kOut    // T *, one scalar in and out
	kArray  // T * followed by its length
	kStdStr // std::string
	kVector // std::vector<T>
	kOption // Option<T> result, Rust only
	kVoid
	kUnsupported
)

// ctype is a parsed C or C++ type.
type ctype struct {
	kind   kind
	base   string // the scalar C type, normalized: "int", "unsigned char", "double", "bool"
	rname  string // Rust only: the scalar Rust type (i32, u8, f64), or the element type of a vector
	elem   kind   // for kOut, kArray and kVector: the element's kind (kInt, kFloat, kBool, kString)
	mut    bool   // kArray: the function may write the array (non-const pointer)
	text   string // the type as written, for messages
	reason string // why kUnsupported
}

// cparam is one parameter of a function as written. A length parameter that
// belongs to an array is folded into the array and not listed.
type cparam struct {
	name string
	t    ctype
	lenT string // kArray: the C type of the folded length parameter, written as it was
}

// cfunc is one non-static function definition found in a unit.
type cfunc struct {
	name    string
	ret     ctype
	params  []cparam
	line    int
	body    string
	reason  string // set when the function cannot be exported
	cpp     bool
	hasErrn bool
	prints  bool
	throws  []string
	rs      *rsInfo // set for Rust functions
}

var floats = map[string]bool{"float": true, "double": true}

// scalarInts are the integer type names a unit may use.
var scalarInts = map[string]bool{
	"char": true, "signed char": true, "unsigned char": true, "short": true, "short int": true, "unsigned short": true,
	"int": true, "unsigned": true, "unsigned int": true, "long": true, "long int": true, "unsigned long": true, "long long": true,
	"unsigned long long": true, "int8_t": true, "uint8_t": true, "int16_t": true, "uint16_t": true, "int32_t": true, "uint32_t": true,
	"int64_t": true, "uint64_t": true, "size_t": true, "ssize_t": true, "ptrdiff_t": true, "intptr_t": true, "uintptr_t": true,
}

var qualifiers = regexp.MustCompile(`\b(const|volatile|register|restrict|__restrict|inline|extern|struct)\b`)

// stripComments blanks comments and string contents' effect on structure while
// keeping offsets and newlines, and blanks preprocessor lines.
func stripComments(src string) string { return stripSource(src, false) }

// stripSource is stripComments; for Rust, a quote starts a character literal only when it looks like one
// (a lifetime such as 'a is code), and # does not start a preprocessor line.
func stripSource(src string, rust bool) string {
	b := []byte(src)
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '/':
			for ; i < len(b) && b[i] != '\n'; i++ {
				b[i] = ' '
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			for ; i < len(b); i++ {
				if b[i] == '*' && i+1 < len(b) && b[i+1] == '/' {
					b[i], b[i+1] = ' ', ' '
					i++
					break
				}
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
		case b[i] == '"' && i+2 < len(b) && b[i+1] == 'C' && b[i+2] == '"':
			i += 2 // extern "C" keeps its language name
		case rust && b[i] == '\'' && (i+2 >= len(b) || (b[i+2] != '\'' && b[i+1] != '\\')):
			// a lifetime or a label, not a character literal
		case b[i] == '"' || b[i] == '\'':
			q := b[i]
			for i++; i < len(b) && b[i] != q && b[i] != '\n'; i++ {
				if b[i] == '\\' {
					b[i] = ' '
					i++
				}
				if i < len(b) && b[i] != '\n' {
					b[i] = ' '
				}
			}
		}
	}
	if rust {
		return string(b)
	}
	// Preprocessor lines, with continuations.
	lines := strings.Split(string(b), "\n")
	cont := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if cont || strings.HasPrefix(t, "#") {
			cont = strings.HasSuffix(strings.TrimRight(l, " \t\r"), "\\")
			lines[i] = strings.Repeat(" ", len(l))
		}
	}
	return strings.Join(lines, "\n")
}

var externC = regexp.MustCompile(`^\s*extern\s*"?\s*C\s*"?\s*$`)

// parseUnit finds the non-static function definitions at the top level of src.
// stripped is src with comments blanked (same offsets); orig is the real text,
// used for bodies so string literals survive.
func parseUnit(orig string, cpp bool) []cfunc {
	stripped := stripComments(orig)
	var funcs []cfunc
	depth := 0
	var stack []bool // one entry per open brace; true for an extern "C" block, which is not nesting
	var head strings.Builder
	headStart := 0
	for i := 0; i < len(stripped); i++ {
		c := stripped[i]
		switch c {
		case ';':
			if depth == 0 {
				head.Reset()
				headStart = i + 1
			}
		case '{':
			if depth > 0 {
				stack = append(stack, false)
				depth++
				continue
			}
			h := strings.TrimSpace(head.String())
			if externC.MatchString(h) {
				stack = append(stack, true)
				head.Reset()
				headStart = i + 1
				continue
			}
			end := matchBrace(stripped, i)
			if f, ok := parseHead(h, cpp); ok {
				lead := len(head.String()) - len(strings.TrimLeft(head.String(), " \t\r\n"))
				f.line = 1 + strings.Count(orig[:headStart+lead], "\n")
				f.body = orig[i:min(end, len(orig))]
				f.cpp = cpp
				analyzeBody(&f)
				funcs = append(funcs, f)
				i = end - 1
				head.Reset()
				headStart = end
				continue
			}
			// a struct, enum, namespace or class body: skip it whole
			i = end - 1
			head.Reset()
			headStart = end
		case '}':
			if n := len(stack); n > 0 {
				if !stack[n-1] {
					depth--
				}
				stack = stack[:n-1]
			}
			if depth == 0 {
				head.Reset()
				headStart = i + 1
			}
		default:
			if depth == 0 {
				head.WriteByte(c)
			}
		}
	}
	return funcs
}

// matchBrace returns the index just after the brace that closes the one at open.
func matchBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

var headRE = regexp.MustCompile(`^(.*?)\b([A-Za-z_]\w*)\s*\(((?s:.*))\)\s*(?:const\s*)?(?:noexcept\s*)?(?:->\s*[\w:<>*&\s]+)?$`)

// parseHead reads "static int f(int a, char *b)" into a cfunc. ok is false for
// anything that is not an exportable function definition (static functions,
// templates, methods, operators, control statements).
func parseHead(h string, cpp bool) (cfunc, bool) {
	h = strings.TrimSpace(h)
	if h == "" || strings.HasPrefix(h, "template") || strings.HasPrefix(h, "typedef") || strings.Contains(h, "=") && !strings.Contains(h, "(") {
		return cfunc{}, false
	}
	m := headRE.FindStringSubmatch(h)
	if m == nil {
		return cfunc{}, false
	}
	pre, name, params := strings.TrimSpace(m[1]), m[2], m[3]
	if regexp.MustCompile(`\bstatic\b`).MatchString(pre) || strings.HasSuffix(pre, "::") || strings.Contains(pre, "operator") || name == "main" ||
		strings.HasPrefix(name, "_") || name == "if" || name == "while" || name == "for" || name == "switch" {
		return cfunc{}, false
	}
	if strings.TrimSpace(pre) == "" { // a constructor or macro use
		return cfunc{}, false
	}
	f := cfunc{name: name, ret: parseType(pre, cpp)}
	f.params = parseParams(&f, params, cpp)
	return f, true
}

func splitParams(s string) []string {
	var out []string
	depth, last := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(', '[':
			depth++
		case '>', ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[last:i])
				last = i + 1
			}
		}
	}
	out = append(out, s[last:])
	return out
}

var lenName = regexp.MustCompile(`^(n|len|length|count|size|num|\w+_(len|n|count|size|length))$`)

// parseParams reads the parameter list. A pointer followed by an integer
// parameter named like a length becomes one array parameter.
func parseParams(f *cfunc, list string, cpp bool) []cparam {
	list = strings.TrimSpace(list)
	if list == "" || list == "void" {
		return nil
	}
	type raw struct {
		name, typ string
	}
	var raws []raw
	for i, piece := range splitParams(list) {
		piece = strings.TrimSpace(piece)
		if piece == "..." {
			f.reason = "takes a variable argument list"
			continue
		}
		if k := strings.Index(piece, "="); k >= 0 { // a C++ default argument
			piece = strings.TrimSpace(piece[:k])
		}
		arr := ""
		if k := strings.Index(piece, "["); k >= 0 {
			arr = "*"
			piece = strings.TrimSpace(piece[:k])
		}
		name, typ := fmt.Sprintf("arg%d", i), piece
		if m := regexp.MustCompile(`^(.*?[\s*&>])([A-Za-z_]\w*)$`).FindStringSubmatch(piece); m != nil && !isTypeWord(m[2]) && !scalarInts[m[2]] {
			typ, name = m[1], m[2]
		}
		raws = append(raws, raw{name, strings.TrimSpace(typ) + arr})
	}
	var out []cparam
	for i := 0; i < len(raws); i++ {
		t := parseType(raws[i].typ, cpp)
		p := cparam{name: raws[i].name, t: t}
		if (t.kind == kOut) && i+1 < len(raws) {
			nt := parseType(raws[i+1].typ, cpp)
			if nt.kind == kInt && lenName.MatchString(raws[i+1].name) && t.elem != kString {
				p.t.kind = kArray
				p.t.mut = !strings.Contains(raws[i].typ, "const")
				p.lenT = strings.TrimSpace(raws[i+1].typ)
				i++
			}
		}
		out = append(out, p)
	}
	return out
}

func isTypeWord(s string) bool {
	switch s {
	case "int", "char", "short", "long", "unsigned", "signed", "float", "double", "bool", "void", "size_t":
		return true
	}
	return false
}

var vectorRE = regexp.MustCompile(`^(?:std::)?vector\s*<\s*(.+?)\s*>$`)

// parseType classifies a type as written.
func parseType(text string, cpp bool) ctype {
	orig := strings.TrimSpace(text)
	t := strings.TrimSpace(qualifiers.ReplaceAllString(orig, " "))
	isConst := regexp.MustCompile(`\bconst\b`).MatchString(orig)
	ref := strings.HasSuffix(strings.TrimSpace(t), "&")
	t = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), "&"))
	ptr := strings.Count(t, "*")
	t = strings.TrimSpace(strings.ReplaceAll(t, "*", " "))
	t = strings.Join(strings.Fields(t), " ")
	res := ctype{text: orig}
	switch {
	case t == "void" && ptr == 0:
		res.kind = kVoid
		return res
	case cpp && (t == "std::string" || t == "string") && ptr == 0:
		if ref && !isConst {
			return unsupported(res, "takes a non-const std::string reference")
		}
		res.kind = kStdStr
		return res
	case cpp && ptr == 0 && vectorRE.MatchString(t):
		inner := vectorRE.FindStringSubmatch(t)[1]
		et := parseType(inner, cpp)
		if ref && !isConst {
			return unsupported(res, "takes a non-const std::vector reference")
		}
		switch et.kind {
		case kInt, kFloat, kBool:
			res.kind, res.elem, res.base = kVector, et.kind, et.base
		case kStdStr:
			res.kind, res.elem = kVector, kString
		default:
			return unsupported(res, "std::vector of an unsupported element type")
		}
		return res
	case t == "char" && ptr == 1:
		if isConst {
			res.kind = kString
			return res
		}
		return unsupported(res, "takes a writable char buffer")
	case ptr == 0 && ref:
		return unsupported(res, "takes a reference to a scalar")
	}
	if ptr > 1 {
		return unsupported(res, "has a pointer to a pointer")
	}
	base := t
	switch {
	case scalarInts[base]:
		res.kind, res.base = kInt, base
	case floats[base]:
		res.kind, res.base = kFloat, base
	case base == "bool" || base == "_Bool":
		res.kind, res.base = kBool, "bool"
	default:
		return unsupported(res, "uses the unsupported type "+orig)
	}
	if ptr == 1 {
		res.elem = res.kind
		res.kind = kOut
		res.mut = !isConst
	}
	return res
}

func unsupported(t ctype, reason string) ctype {
	t.kind = kUnsupported
	t.reason = reason
	return t
}

var (
	errnoRE  = regexp.MustCompile(`\berrno\b`)
	printRE  = regexp.MustCompile(`\b(printf|puts|putchar|fputs|fprintf|fwrite|putc)\s*\(|std::cout|std::printf`)
	throwRE  = regexp.MustCompile(`\bthrow\s+(?:std::)?([A-Za-z_][\w:]*)\s*[({]`)
	stateRE  = regexp.MustCompile(`\b(getenv|setenv|putenv)\s*\(`)
	stderrRE = regexp.MustCompile(`\b(fprintf\s*\(\s*stderr|perror)\b`)
)

func analyzeBody(f *cfunc) {
	f.hasErrn = errnoRE.MatchString(f.body)
	f.prints = printRE.MatchString(f.body) && !stderrRE.MatchString(f.body) || (printRE.MatchString(f.body) && regexp.MustCompile(`\b(printf|puts|putchar)\s*\(|std::cout`).MatchString(f.body))
	for _, m := range throwRE.FindAllStringSubmatch(f.body, -1) {
		name := m[1]
		if !strings.HasPrefix(name, "std::") && stdExceptions[name] {
			name = "std::" + name
		}
		f.throws = append(f.throws, name)
	}
	if f.reason == "" && stateRE.MatchString(f.body) {
		f.reason = "reads the environment (getenv)"
	}
}

var stdExceptions = map[string]bool{
	"invalid_argument": true, "out_of_range": true, "runtime_error": true, "logic_error": true, "domain_error": true,
	"length_error": true, "overflow_error": true, "underflow_error": true, "range_error": true,
}

// hintOf maps a classified type to a manifest hint.
func hintOf(t ctype) string {
	switch t.kind { //nolint:exhaustive // the other kinds do not apply here
	case kInt:
		return "int"
	case kFloat:
		return "float"
	case kBool:
		return "bool"
	case kString, kStdStr:
		return "string"
	case kOut:
		return hintOf(ctype{kind: t.elem})
	case kOption:
		return hintOf(ctype{kind: t.elem}) + "?"
	case kArray, kVector:
		elem := ctype{kind: t.elem}
		if t.elem == kString {
			return "list<string>"
		}
		return "list<" + hintOf(elem) + ">"
	}
	return "any"
}

// export turns a parsed function into a manifest export, or a kept entry.
func (f cfunc) export(rel string) (manifest.Export, string) {
	reason := f.reason
	if reason == "" && f.ret.kind == kUnsupported {
		reason = "returns " + f.ret.reason[strings.Index(f.ret.reason, " ")+1:]
	}
	if reason == "" && (f.ret.kind == kOut || f.ret.kind == kArray || f.ret.kind == kVector && f.ret.elem == kString) {
		reason = "returns a pointer the caller must manage"
	}
	for _, p := range f.params {
		if reason != "" {
			break
		}
		if p.t.kind == kUnsupported {
			reason = p.t.reason
		}
	}
	if reason != "" {
		return manifest.Export{}, reason
	}
	e := manifest.Export{Name: f.name, File: rel, Line: f.line, Prints: f.prints, ReturnsHint: hintOf(f.ret)}
	if f.ret.kind == kVoid {
		e.ReturnsHint = "any"
	}
	for _, p := range f.params {
		native := p.t.base
		if p.t.rname != "" {
			native = p.t.rname // Rust: i32, u8, f64
		}
		switch p.t.kind { //nolint:exhaustive // the other kinds do not apply here
		case kString, kStdStr:
			native = "string"
		case kVector:
			if p.t.elem == kString {
				native = "string"
			}
		}
		prm := manifest.Param{Name: p.name, Hint: hintOf(p.t), Native: native, Out: p.t.kind == kOut}
		e.Params = append(e.Params, prm)
		if p.t.kind == kOut && p.t.mut || p.t.kind == kArray && p.t.mut {
			e.Mutates = append(e.Mutates, p.name)
		}
	}
	seen := map[string]bool{}
	for _, t := range f.throws {
		if !seen[t] {
			seen[t] = true
			e.Throws = append(e.Throws, manifest.Throw{Type: t, Line: f.line})
		}
	}
	if f.hasErrn {
		e.Throws = append(e.Throws, manifest.Throw{Type: "errno", Line: f.line})
	}
	return e, ""
}
