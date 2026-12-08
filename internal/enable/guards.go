package enable

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/manifest"
)

// guardLangs are the languages that enable by inserting a guard at the entry of
// each exported method instead of appending one block: a Java or Kotlin method
// cannot be rebound after the fact.
var guardLangs = map[string]bool{"java": true, "kt": true, "cs": true}

// insertGuards puts one marked block, a guard, after the opening brace of each
// exported method. A guard hands the call to goanything.GoAnything and returns
// its result; in original mode it does nothing and the method body runs. The
// blocks are whole lines, so removing them restores the file byte for byte.
func insertGuards(m *manifest.Manifest, unit string, src []byte) ([]byte, error) {
	text := string(src)
	type edit struct {
		at   int
		text string
	}
	var edits []edit
	for _, e := range m.Exports {
		if len(e.Mutates) > 0 {
			return nil, fmt.Errorf("%s changes its arguments (%s) and the shim cannot copy them back: %w", e.Name, strings.Join(e.Mutates, ", "), ErrCannotRebind)
		}
		var at int
		var guard string
		var err error
		switch m.Lang {
		case "kt":
			at, guard, err = kotlinGuard(m, e, text)
		case "cs":
			at, guard, err = csharpGuard(m, e, text)
		default:
			at, guard, err = javaGuard(m, e, text)
		}
		if err != nil {
			return nil, err
		}
		indent := lineIndent(text, at) + "    "
		var b strings.Builder
		b.WriteString("\n" + indent + "// " + beginLine(unit) + "\n")
		b.WriteString(indent + guard + "\n")
		b.WriteString(indent + "// " + endLine(unit))
		edits = append(edits, edit{at, b.String()})
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].at > edits[j].at })
	for _, ed := range edits {
		text = text[:ed.at] + ed.text + text[ed.at:]
	}
	return []byte(text), nil
}

// lineIndent returns the leading whitespace of the line that holds offset at.
func lineIndent(text string, at int) string {
	start := strings.LastIndex(text[:at], "\n") + 1
	end := start
	for end < len(text) && (text[end] == ' ' || text[end] == '\t') {
		end++
	}
	return text[start:end]
}

// matchParen returns the index of the parenthesis that closes the one at open.
func matchParen(s string, open int) int {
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

// splitTop splits s at commas that are not inside <>, () or [].
func splitTop(s string) []string {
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
	if rest := s[last:]; strings.TrimSpace(rest) != "" {
		out = append(out, rest)
	}
	return out
}

var javaBoxes = map[string]string{
	"int": "Integer", "long": "Long", "short": "Short", "byte": "Byte", "double": "Double",
	"float": "Float", "boolean": "Boolean", "char": "Character",
}

var annotationRE = regexp.MustCompile(`@\w+(\([^)]*\))?\s*`)

// rawType removes generic arguments: "List<String>[]" is "List[]".
func rawType(t string) string {
	var b strings.Builder
	depth := 0
	for _, r := range t {
		switch {
		case r == '<':
			depth++
		case r == '>':
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), "")
}

// bodyBrace finds the "{" that opens the body after the parameter list that
// closes at closeParen. It refuses a body that shares its line with code.
func bodyBrace(text string, closeParen int, name string, thrown bool) (int, error) {
	i := closeParen + 1
	rest := text[i:]
	re := regexp.MustCompile(`^\s*(?::\s*[^{=\n]+)?\s*`)
	if thrown {
		re = regexp.MustCompile(`^\s*(?:throws\s+[\w.,\s]+)?`)
	}
	loc := re.FindStringIndex(rest)
	j := i
	if loc != nil {
		j = i + loc[1]
	}
	if j >= len(text) || text[j] != '{' {
		return 0, fmt.Errorf("%s has no block body (an abstract method or an expression body): write it with braces, then enable again: %w", name, ErrCannotRebind)
	}
	k := j + 1
	for k < len(text) && (text[k] == ' ' || text[k] == '\t' || text[k] == '\r') {
		k++
	}
	if k < len(text) && text[k] != '\n' {
		return 0, fmt.Errorf("the body of %s starts on the line of its brace: put its first statement on a new line, then enable again: %w", name, ErrCannotRebind)
	}
	return j + 1, nil
}

type javaParam struct{ typ, name string }

func javaParams(list string) ([]javaParam, error) {
	var out []javaParam
	for _, piece := range splitTop(list) {
		piece = strings.TrimSpace(annotationRE.ReplaceAllString(piece, ""))
		piece = strings.TrimSpace(strings.TrimPrefix(piece, "final "))
		if strings.Contains(piece, "...") {
			return nil, fmt.Errorf("a varargs parameter (%s): %w", piece, ErrCannotRebind)
		}
		cut := strings.LastIndexAny(piece, " \t")
		if cut < 0 {
			return nil, fmt.Errorf("cannot read the parameter %q: %w", piece, ErrCannotRebind)
		}
		out = append(out, javaParam{typ: strings.TrimSpace(piece[:cut]), name: strings.TrimSpace(piece[cut+1:])})
	}
	return out, nil
}

func javaGuard(m *manifest.Manifest, e manifest.Export, text string) (int, string, error) {
	re := regexp.MustCompile(`\bpublic\s+static\s+(?:(?:final|synchronized)\s+)*([\w.<>\[\]?, ]+?)\s+` + regexp.QuoteMeta(e.Name) + `\s*\(`)
	locs := re.FindAllStringSubmatchIndex(text, -1)
	if len(locs) != 1 {
		return 0, "", fmt.Errorf("%s is not declared exactly once as a public static method in %s: %w", e.Name, m.Unit, ErrCannotRebind)
	}
	loc := locs[0]
	ret := strings.TrimSpace(text[loc[2]:loc[3]])
	open := loc[1] - 1
	closeP := matchParen(text, open)
	if closeP < 0 {
		return 0, "", fmt.Errorf("cannot read the parameters of %s: %w", e.Name, ErrCannotRebind)
	}
	params, err := javaParams(text[open+1 : closeP])
	if err != nil {
		return 0, "", fmt.Errorf("%s: %w", e.Name, err)
	}
	at, err := bodyBrace(text, closeP, e.Name, true)
	if err != nil {
		return 0, "", err
	}
	class := strings.TrimSuffix(path.Base(m.Unit), path.Ext(m.Unit))
	var types, args []string
	for _, p := range params {
		types = append(types, rawType(p.typ)+".class")
		args = append(args, p.name)
	}
	argList := ""
	if len(args) > 0 {
		argList = ", " + strings.Join(args, ", ")
	}
	call := fmt.Sprintf("goanything.GoAnything.call(%s.class, %q, new Class<?>[] {%s}, %s.class%s)", class, e.Name, strings.Join(types, ", "), rawType(ret), argList)
	switch {
	case ret == "void":
		return at, fmt.Sprintf("if (goanything.GoAnything.takes(%q)) { %s; return; }", e.Name, call), nil
	case javaBoxes[ret] != "":
		return at, fmt.Sprintf("if (goanything.GoAnything.takes(%q)) { return (%s) %s; }", e.Name, javaBoxes[ret], call), nil
	}
	return at, fmt.Sprintf("if (goanything.GoAnything.takes(%q)) { return (%s) %s; }", e.Name, ret, call), nil
}

var kotlinClassExpr = map[string]string{
	"Int": "Int::class.javaPrimitiveType!!", "Long": "Long::class.javaPrimitiveType!!", "Short": "Short::class.javaPrimitiveType!!",
	"Byte": "Byte::class.javaPrimitiveType!!", "Double": "Double::class.javaPrimitiveType!!", "Float": "Float::class.javaPrimitiveType!!",
	"Boolean": "Boolean::class.javaPrimitiveType!!", "Char": "Char::class.javaPrimitiveType!!", "String": "String::class.java",
	"CharSequence": "CharSequence::class.java", "IntArray": "IntArray::class.java", "LongArray": "LongArray::class.java",
	"DoubleArray": "DoubleArray::class.java", "ByteArray": "ByteArray::class.java", "List": "java.util.List::class.java",
	"MutableList": "java.util.List::class.java", "Map": "java.util.Map::class.java", "Set": "java.util.Set::class.java",
}

func kotlinClass(t string) (string, bool) {
	t = strings.TrimSuffix(strings.TrimSpace(t), "?")
	if i := strings.Index(t, "<"); i >= 0 {
		t = t[:i]
	}
	if strings.TrimSuffix(strings.TrimSpace(t), "?") != t {
		return "", false
	}
	expr, ok := kotlinClassExpr[t]
	return expr, ok
}

var packageRE = regexp.MustCompile(`(?m)^\s*package\s+([\w.]+)`)

func kotlinGuard(m *manifest.Manifest, e manifest.Export, text string) (int, string, error) {
	re := regexp.MustCompile(`(?m)^[ \t]*(?:public\s+)?fun\s+` + regexp.QuoteMeta(e.Name) + `\s*\(`)
	locs := re.FindAllStringIndex(text, -1)
	if len(locs) != 1 {
		return 0, "", fmt.Errorf("%s is not declared exactly once as a top-level fun in %s: %w", e.Name, m.Unit, ErrCannotRebind)
	}
	open := locs[0][1] - 1
	closeP := matchParen(text, open)
	if closeP < 0 {
		return 0, "", fmt.Errorf("cannot read the parameters of %s: %w", e.Name, ErrCannotRebind)
	}
	var types, args []string
	for _, piece := range splitTop(text[open+1 : closeP]) {
		name, typ, ok := strings.Cut(piece, ":")
		if !ok {
			return 0, "", fmt.Errorf("cannot read the parameter %q of %s: %w", strings.TrimSpace(piece), e.Name, ErrCannotRebind)
		}
		typ, _, _ = strings.Cut(typ, "=")
		expr, known := kotlinClass(typ)
		if !known {
			return 0, "", fmt.Errorf("parameter %s of %s has the type %s, which the guard cannot name: %w", strings.TrimSpace(name), e.Name, strings.TrimSpace(typ), ErrCannotRebind)
		}
		types = append(types, expr)
		args = append(args, strings.TrimSpace(name))
	}
	at, err := bodyBrace(text, closeP, e.Name, false)
	if err != nil {
		return 0, "", err
	}
	ret := "Unit"
	if rm := regexp.MustCompile(`^\s*:\s*([^{=\n]+?)\s*\{`).FindStringSubmatch(text[closeP+1:]); rm != nil {
		ret = rm[1]
	}
	owner := strings.TrimSuffix(path.Base(m.Unit), path.Ext(m.Unit))
	owner = strings.ToUpper(owner[:1]) + owner[1:] + "Kt"
	if pm := packageRE.FindStringSubmatch(text); pm != nil {
		owner = pm[1] + "." + owner
	}
	argList := ""
	if len(args) > 0 {
		argList = ", " + strings.Join(args, ", ")
	}
	classArr := "arrayOf<Class<*>>(" + strings.Join(types, ", ") + ")"
	if ret == "Unit" {
		call := fmt.Sprintf("goanything.GoAnything.call(Class.forName(%q), %q, %s, Void.TYPE%s)", owner, e.Name, classArr, argList)
		return at, fmt.Sprintf("if (goanything.GoAnything.takes(%q)) { %s; return }", e.Name, call), nil
	}
	retClass, known := kotlinClass(ret)
	if !known {
		return 0, "", fmt.Errorf("%s returns %s, which the guard cannot name: %w", e.Name, ret, ErrCannotRebind)
	}
	call := fmt.Sprintf("goanything.GoAnything.call(Class.forName(%q), %q, %s, %s%s)", owner, e.Name, classArr, retClass, argList)
	return at, fmt.Sprintf("if (goanything.GoAnything.takes(%q)) { return %s as %s }", e.Name, call, ret), nil
}

var csAttributeRE = regexp.MustCompile(`^\s*(?:\[[^\]]+\]\s*)+`)

func csharpGuard(m *manifest.Manifest, e manifest.Export, text string) (int, string, error) {
	re := regexp.MustCompile(`\bpublic\s+static\s+(?:(?:async|unsafe)\s+)*([\w.<>\[\]?, ]+?)\s+` + regexp.QuoteMeta(e.Name) + `\s*\(`)
	locs := re.FindAllStringSubmatchIndex(text, -1)
	if len(locs) != 1 {
		return 0, "", fmt.Errorf("%s is not declared exactly once as a public static method in %s: %w", e.Name, m.Unit, ErrCannotRebind)
	}
	loc := locs[0]
	ret := strings.TrimSpace(text[loc[2]:loc[3]])
	open := loc[1] - 1
	closeP := matchParen(text, open)
	if closeP < 0 {
		return 0, "", fmt.Errorf("cannot read the parameters of %s: %w", e.Name, ErrCannotRebind)
	}
	var types, args []string
	for _, piece := range splitTop(text[open+1 : closeP]) {
		piece, _, _ = strings.Cut(piece, "=")
		// Drop attributes ([In], [NotNull]) at the start of the parameter; the [] of an array type stays.
		piece = strings.TrimSpace(csAttributeRE.ReplaceAllString(piece, ""))
		for _, bad := range []string{"ref ", "out ", "params ", "this ", "in "} {
			if strings.HasPrefix(piece, bad) {
				return 0, "", fmt.Errorf("%s has a %s parameter: %w", e.Name, strings.TrimSpace(bad), ErrCannotRebind)
			}
		}
		cut := strings.LastIndexAny(piece, " \t")
		if cut < 0 {
			return 0, "", fmt.Errorf("cannot read the parameter %q of %s: %w", piece, e.Name, ErrCannotRebind)
		}
		types = append(types, "typeof("+strings.TrimSpace(piece[:cut])+")")
		args = append(args, strings.TrimSpace(piece[cut+1:]))
	}
	at, err := bodyBrace(text, closeP, e.Name, false)
	if err != nil {
		return 0, "", err
	}
	if strings.Contains(text[loc[0]:loc[1]], "async") || strings.HasPrefix(ret, "Task") {
		return 0, "", fmt.Errorf("%s is async, and the guard cannot await: %w", e.Name, ErrCannotRebind)
	}
	class := strings.TrimSuffix(path.Base(m.Unit), path.Ext(m.Unit))
	argList := ""
	if len(args) > 0 {
		argList = ", " + strings.Join(args, ", ")
	}
	retType := "typeof(" + ret + ")"
	call := fmt.Sprintf("GoAnything.Call(typeof(%s), %q, new System.Type[] {%s}, %s%s)", class, e.Name, strings.Join(types, ", "), retType, argList)
	if ret == "void" {
		return at, fmt.Sprintf("if (GoAnything.Takes(%q)) { %s; return; }", e.Name, call), nil
	}
	return at, fmt.Sprintf("if (GoAnything.Takes(%q)) { return (%s)%s; }", e.Name, ret, call), nil
}
