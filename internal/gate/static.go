package gate

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

// recorded is what the recording says, gathered in one pass.
type recorded struct {
	perFn    map[string]int
	errFns   map[string]bool
	errTypes map[string]bool
	strs     map[string]bool
	nums     map[float64]bool // absolute values
}

func readRecorded(unitDir string) (*recorded, error) {
	f, err := os.Open(filepath.Join(unitDir, cases.CasesFile))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	rec := &recorded{perFn: map[string]int{}, errFns: map[string]bool{}, errTypes: map[string]bool{}, strs: map[string]bool{}, nums: map[float64]bool{}}
	for c, err := range cases.Read(f) {
		if err != nil {
			return nil, err
		}
		rec.perFn[c.Fn]++
		if c.Result.IsErr() {
			rec.errFns[c.Fn] = true
			rec.errTypes[c.Result.Err.Type] = true
			continue
		}
		rec.collect(c.Result.OK)
	}
	return rec, nil
}

// collect gathers the strings of 4 or more bytes and the numbers of 3 or more
// significant digits in v.
func (rec *recorded) collect(v value.V) {
	switch x := v.(type) {
	case value.String:
		if len(x) >= 4 {
			rec.strs[string(x)] = true
		}
	case value.Int:
		rec.addNum(float64(x))
	case value.Float:
		rec.addNum(float64(x))
	case value.List:
		for _, e := range x {
			rec.collect(e)
		}
	case value.Tuple:
		for _, e := range x {
			rec.collect(e)
		}
	case value.Set:
		for _, e := range x.Items {
			rec.collect(e)
		}
	case value.Object:
		for _, e := range x.Entries {
			rec.collect(e.Value)
		}
	case value.Map:
		for _, p := range x.Pairs {
			rec.collect(p.Key)
			rec.collect(p.Value)
		}
	case value.Instance:
		rec.collect(x.Fields)
	}
}

func (rec *recorded) addNum(f float64) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return
	}
	f = math.Abs(f)
	if interestingNumber(f) {
		rec.nums[f] = true
	}
}

// interestingNumber says whether a number is a plausible hard-coded result: at
// least three significant digits and not one of the everyday constants.
func interestingNumber(f float64) bool {
	switch f {
	case 0, 1, 2, 10, 100:
		return false
	}
	return sigDigits(strconv.FormatFloat(f, 'g', -1, 64)) >= 3
}

// sigDigits counts the digits of a decimal number's mantissa without leading zeros.
func sigDigits(text string) int {
	text = strings.TrimLeft(text, "+-")
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		text = text[:i]
	}
	digits := strings.TrimLeft(strings.ReplaceAll(strings.ReplaceAll(text, ".", ""), "_", ""), "0")
	return len(digits)
}

// position formats a token position relative to the unit directory.
func (r *run) position(fset *token.FileSet, file string, p token.Pos) string {
	rel, err := filepath.Rel(r.unitDir, file)
	if err != nil {
		rel = file
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(rel), fset.Position(p).Line)
}

// parsed is one parsed port file with its comments by line.
type parsed struct {
	path     string
	fset     *token.FileSet
	file     *ast.File
	comments map[int]string // line -> all comment text on that line
	lines    []string
}

func (r *run) parsePort() ([]parsed, error) {
	var out []parsed
	for _, path := range r.portDirs.port {
		fset := token.NewFileSet()
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
		}
		cm := map[int]string{}
		for _, g := range f.Comments {
			for _, c := range g.List {
				line := fset.Position(c.Pos()).Line
				cm[line] += c.Text
			}
		}
		out = append(out, parsed{path: path, fset: fset, file: f, comments: cm, lines: strings.Split(string(src), "\n")})
	}
	return out, nil
}

// each runs a check over the parsed port files and reports its findings.
func (r *run) each(name, okDetail, fix string, find func(p parsed) []string) {
	files, err := r.parsePort()
	if err != nil {
		r.fail(name, err.Error(), "fix the syntax error first")
		return
	}
	var found []string
	for _, p := range files {
		found = append(found, find(p)...)
	}
	if len(found) > 0 {
		r.fail(name, summarize(found), fix)
		return
	}
	r.pass(name, okDetail)
}

func summarize(found []string) string {
	const show = 4
	if len(found) <= show {
		return strings.Join(found, "; ")
	}
	return strings.Join(found[:show], "; ") + fmt.Sprintf("; and %d more", len(found)-show)
}

// stubs: no garuntime.Unported( left.
func (r *run) checkStubs() {
	r.each(CheckStubs, "no garuntime.Unported call is left", "port the remaining functions", func(p parsed) []string {
		var out []string
		ast.Inspect(p.file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Unported" {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "garuntime" {
						out = append(out, r.position(p.fset, p.path, call.Pos())+" garuntime.Unported is still called")
					}
				}
			}
			return true
		})
		return out
	})
}

// unsafe: unsafe, import "C" and //go:linkname need a SAFETY comment above.
func (r *run) checkUnsafe() {
	r.each(CheckUnsafe, "no unsafe, cgo or linkname in the port", "remove it, or justify it with a `// SAFETY: <reason>` comment on the line above", func(p parsed) []string {
		var out []string
		hasSafety := func(line int) bool {
			if line-2 < 0 || line-2 >= len(p.lines) {
				return false
			}
			t := strings.TrimSpace(p.lines[line-2])
			return strings.HasPrefix(t, "// SAFETY:") && len(strings.TrimSpace(strings.TrimPrefix(t, "// SAFETY:"))) > 0
		}
		for _, im := range p.file.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			if path == "unsafe" || path == "C" {
				if line := p.fset.Position(im.Pos()).Line; !hasSafety(line) {
					out = append(out, r.position(p.fset, p.path, im.Pos())+" imports "+strconv.Quote(path)+" without a SAFETY comment")
				}
			}
		}
		for _, g := range p.file.Comments {
			for _, c := range g.List {
				if strings.HasPrefix(c.Text, "//go:linkname") {
					if line := p.fset.Position(c.Pos()).Line; !hasSafety(line) {
						out = append(out, r.position(p.fset, p.path, c.Pos())+" uses //go:linkname without a SAFETY comment")
					}
				}
			}
		}
		return out
	})
}

// literals: no recorded results as Go literals.
func (r *run) checkLiterals() {
	if r.rec == nil {
		r.skip(CheckLiterals, "the recording is not usable")
		return
	}
	r.each(CheckLiterals, "no recorded result is hard-coded", "compute the result instead of copying it from cases.jsonl, or mark a real constant with `// recorded-literal: <reason>`", func(p parsed) []string {
		var out []string
		skip := map[ast.Node]bool{}
		ast.Inspect(p.file, func(n ast.Node) bool {
			if n == nil || skip[n] {
				return false
			}
			switch x := n.(type) {
			case *ast.ImportSpec:
				return false
			case *ast.BinaryExpr:
				if s, count, ok := foldStrings(x); ok && count <= 6 {
					markSkip(x, skip)
					out = append(out, r.literalFinding(p, x.Pos(), s)...)
					return false
				}
			case *ast.BasicLit:
				switch x.Kind { //nolint:exhaustive // only these literal kinds can be recorded results
				case token.STRING:
					if s, err := strconv.Unquote(x.Value); err == nil {
						out = append(out, r.literalFinding(p, x.Pos(), s)...)
					}
				case token.INT, token.FLOAT:
					out = append(out, r.numberFinding(p, x)...)
				}
			}
			return true
		})
		return out
	})
}

func markSkip(n ast.Node, skip map[ast.Node]bool) {
	ast.Inspect(n, func(c ast.Node) bool {
		if c != nil && c != n {
			skip[c] = true
		}
		return true
	})
}

// foldStrings joins a chain of string literals joined by +.
func foldStrings(e ast.Expr) (string, int, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", 0, false
		}
		s, err := strconv.Unquote(x.Value)
		return s, 1, err == nil
	case *ast.ParenExpr:
		return foldStrings(x.X)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", 0, false
		}
		l, ln, lok := foldStrings(x.X)
		rr, rn, rok := foldStrings(x.Y)
		return l + rr, ln + rn, lok && rok
	}
	return "", 0, false
}

func (r *run) literalFinding(p parsed, pos token.Pos, s string) []string {
	if len(s) < 4 || !r.rec.strs[s] || strings.Contains(r.origSrc, s) || hasMarker(p, pos, "recorded-literal:") {
		return nil
	}
	return []string{fmt.Sprintf("%s string %s is a recorded result", r.position(p.fset, p.path, pos), strconv.Quote(truncateText(s, 24)))}
}

func (r *run) numberFinding(p parsed, lit *ast.BasicLit) []string {
	text := strings.ReplaceAll(lit.Value, "_", "")
	var f float64
	if n, err := strconv.ParseInt(text, 0, 64); err == nil {
		f = float64(n)
	} else if g, err := strconv.ParseFloat(text, 64); err == nil {
		f = g
	} else {
		return nil
	}
	if !r.rec.nums[math.Abs(f)] || strings.Contains(r.origSrc, text) || strings.Contains(r.origSrc, strconv.FormatFloat(f, 'g', -1, 64)) || hasMarker(p, lit.Pos(), "recorded-literal:") {
		return nil
	}
	return []string{fmt.Sprintf("%s number %s is a recorded result", r.position(p.fset, p.path, lit.Pos()), lit.Value)}
}

func truncateText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "..."
}

// hasMarker reports whether the line of pos carries `// <marker> <reason>`.
func hasMarker(p parsed, pos token.Pos, marker string) bool {
	c := p.comments[p.fset.Position(pos).Line]
	i := strings.Index(c, marker)
	return i >= 0 && strings.TrimSpace(c[i+len(marker):]) != ""
}

// panics: no panic( in the port of an export that has error cases.
func (r *run) checkPanics() {
	if r.rec == nil {
		r.skip(CheckPanics, "the recording is not usable")
		return
	}
	fallible := map[string]bool{}
	for _, e := range r.m.Exports {
		if r.rec.errFns[e.FullName()] {
			fallible[e.GoName] = true
		}
	}
	r.each(CheckPanics, "no panic in functions that have error cases", "return garuntime.Errorf(...) instead of panicking, or explain with `// INFALLIBLE: <why>`", func(p parsed) []string {
		var out []string
		for _, d := range p.file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !fallible[fn.Name.Name] {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" && !hasMarker(p, call.Pos(), "INFALLIBLE:") {
					out = append(out, r.position(p.fset, p.path, call.Pos())+" panic in "+fn.Name.Name+", which has error cases")
				}
				return true
			})
		}
		return out
	})
}

// checkErrors: every throw-site type of the manifest has an error case.
func (r *run) checkErrors() {
	if r.rec == nil {
		r.skip(CheckErrors, "the recording is not usable")
		return
	}
	var missing []string
	for _, t := range r.m.ThrowTypes() {
		if !hasErrType(r.rec.errTypes, t) {
			missing = append(missing, t)
		}
	}
	if len(missing) > 0 {
		r.fail(CheckErrors, "no recorded error case of type "+strings.Join(missing, ", "), "add inputs that reach the throw sites (record --inputs), then record again")
		return
	}
	r.pass(CheckErrors, fmt.Sprintf("every throw-site type has an error case (%d types)", len(r.m.ThrowTypes())))
}

// checkSize: the port stays within 3x the original plus 50 lines.
func (r *run) checkSize() {
	port := 0
	for _, f := range r.portDirs.port {
		data, err := os.ReadFile(f)
		if err != nil {
			r.fail(CheckSize, err.Error(), "")
			return
		}
		port += nonBlankLines(string(data))
	}
	limit := 3*nonBlankLines(r.origSrc) + 50
	if port > limit && r.o.AcceptSize {
		r.pass(CheckSize, fmt.Sprintf("%d port lines, over the limit of %d: waived with --accept-size", port, limit))
		return
	}
	if port > limit {
		r.fail(CheckSize, fmt.Sprintf("the port has %d lines and the limit is %d (3x the original's %d + 50)", port, limit, nonBlankLines(r.origSrc)), "remove tables, copied data and dead code; a port should be about as big as the original (the owner may waive the limit with --accept-size)")
		return
	}
	r.pass(CheckSize, fmt.Sprintf("%d port lines, limit %d", port, limit))
}

func nonBlankLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// spawnPatterns say that an original starts processes, by language.
var spawnPatterns = map[string]*regexp.Regexp{
	"js":  regexp.MustCompile(`child_process|\bexecSync\b|\bspawnSync\b|\bexecFile\b`),
	"py":  regexp.MustCompile(`\bsubprocess\b|os\.system|os\.popen|os\.spawn|os\.exec\w*|\bpty\b`),
	"rb":  regexp.MustCompile("\\bsystem\\(|`|Open3|\\bspawn\\(|\\bexec\\(|%x\\(|IO\\.popen"),
	"php": regexp.MustCompile(`\b(exec|shell_exec|system|passthru|proc_open|popen)\s*\(|` + "`"),
}

// checkSpawns: os/exec only if the original starts processes.
func (r *run) checkSpawns() {
	users := r.importers("os/exec")
	if len(users) == 0 {
		r.pass(CheckSpawns, "the port does not import os/exec")
		return
	}
	if re, ok := spawnPatterns[r.m.Lang]; ok && re.MatchString(r.origSrc) {
		r.pass(CheckSpawns, "os/exec is used, and the original starts processes too")
		return
	}
	r.fail(CheckSpawns, "os/exec is imported by "+strings.Join(users, ", ")+" but the original starts no process", "port the logic in Go instead of calling out to a program")
}

func (r *run) importers(path string) []string {
	files, err := r.parsePort()
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range files {
		for _, im := range p.file.Imports {
			if got, _ := strconv.Unquote(im.Path.Value); got == path {
				rel, _ := filepath.Rel(r.unitDir, p.path)
				out = append(out, filepath.ToSlash(rel))
			}
		}
	}
	return out
}

// staticLangs are the languages with fixed-width integers.
var staticLangs = map[string]bool{"java": true, "kt": true, "cs": true, "c": true, "cpp": true, "rs": true}

// checkOverflow: a port of a fixed-width integer function uses the same Go width.
func (r *run) checkOverflow() {
	if !staticLangs[r.m.Lang] {
		r.pass(CheckOverflow, "not applicable: "+r.m.Lang+" has no fixed-width integers")
		return
	}
	files, err := r.parsePort()
	if err != nil {
		r.fail(CheckOverflow, err.Error(), "fix the syntax error first")
		return
	}
	sigs := map[string]map[int]string{} // go name -> param index -> Go type text
	for _, p := range files {
		for _, d := range p.file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
				sigs[fn.Name.Name] = paramTypes(fn)
			}
		}
	}
	var bad []string
	for _, e := range r.m.Exports {
		got, ok := sigs[e.GoName]
		if !ok {
			continue
		}
		offset := 0
		if e.Prints {
			offset = 1
		}
		mutated := map[string]bool{}
		for _, n := range e.Mutates {
			mutated[n] = true
		}
		for i, prm := range e.Params {
			want := bridge.GoType(prm.Hint, prm.Native, r.m.Lang)
			if !isIntType(want) {
				continue
			}
			if mutated[prm.Name] {
				want = "*" + want // an out-parameter is a pointer in the port
			}
			if have := got[i+offset]; have != want {
				bad = append(bad, fmt.Sprintf("%s parameter %s is %s, the original's %s needs %s", e.GoName, prm.Name, have, prm.Native, want))
			}
		}
	}
	if len(bad) > 0 {
		r.fail(CheckOverflow, summarize(bad), "use the Go integer type of the same width so overflow behaves the same")
		return
	}
	r.pass(CheckOverflow, "integer parameters keep the original's width")
}

func isIntType(t string) bool {
	switch t {
	case "int8", "int16", "int32", "int64", "uint8", "uint16", "uint32", "uint64":
		return true
	}
	return false
}

func paramTypes(fn *ast.FuncDecl) map[int]string {
	out := map[int]string{}
	i := 0
	for _, f := range fn.Type.Params.List {
		n := max(1, len(f.Names))
		text := types(f.Type)
		for k := 0; k < n; k++ {
			out[i] = text
			i++
		}
	}
	return out
}

func types(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return "*" + types(x.X)
	case *ast.ArrayType:
		return "[]" + types(x.Elt)
	case *ast.SelectorExpr:
		return types(x.X) + "." + x.Sel.Name
	}
	return "?"
}

// hasErrType reports whether a recorded error type matches a throw-site name. A
// recording may qualify a class with its module or namespace (roman.OutOfRangeError,
// Shellwords::Error) where the throw site names the bare class.
func hasErrType(recorded map[string]bool, name string) bool {
	if recorded[name] {
		return true
	}
	for t := range recorded {
		if strings.HasSuffix(t, "."+name) || strings.HasSuffix(t, "::"+name) {
			return true
		}
	}
	return false
}
