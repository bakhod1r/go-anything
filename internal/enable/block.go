package enable

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bakhod1r/go-anything/internal/manifest"
)

// beginLine and endLine are the marker lines of the block, without the comment prefix.
func beginLine(unit string) string {
	return fmt.Sprintf(">>> go-anything:%s on -- remove with `go-anything disable go/%s`; do not edit inside", unit, unit)
}

func endLine(unit string) string { return "<<< go-anything:" + unit }

// renderBlock returns the block: begin marker, the rebinding lines, end marker.
func renderBlock(unit, comment string, body []string) []byte {
	var b bytes.Buffer
	b.WriteString(comment + " " + beginLine(unit) + "\n")
	for _, l := range body {
		b.WriteString(l + "\n")
	}
	b.WriteString(comment + " " + endLine(unit) + "\n")
	return b.Bytes()
}

// isBegin and isEnd match a marker line of this unit whatever the comment syntax.
func isBegin(line []byte, unit string) bool {
	t := strings.TrimSpace(string(line))
	return strings.HasSuffix(t, beginLine(unit)) && (strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#"))
}

func isEnd(line []byte, unit string) bool {
	t := strings.TrimSpace(string(line))
	return (strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#")) && strings.TrimSpace(strings.TrimLeft(t, "/#")) == endLine(unit)
}

func hasBlock(data []byte, unit string) bool {
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		if isBegin(line, unit) {
			return true
		}
	}
	return false
}

// stripUnitBlock removes the unit's block, from its begin line through its end
// line, and reports whether it found one. A block with no end marker is an
// error and nothing is returned, so the caller never drops the rest of a file.
func stripUnitBlock(data []byte, unit string) ([]byte, bool, error) {
	var out [][]byte
	in, found := false, false
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		switch {
		case !in && isBegin(line, unit):
			in, found = true, true
		case in && isEnd(line, unit):
			in = false
		case !in:
			out = append(out, line)
		}
	}
	if in {
		return nil, true, fmt.Errorf("block for %s has no end marker %q: %w", unit, endLine(unit), ErrCannotRebind)
	}
	return bytes.Join(out, nil), found, nil
}

// relImport returns the path of target relative to dir, with forward slashes
// and a leading "./" when it does not climb.
func relImport(dir, target string) (string, error) {
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		return "", err
	}
	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, ".") {
		rel = "./" + rel
	}
	return rel, nil
}

// bindLines returns the lines of the block for the manifest's language and the
// comment prefix.
func bindLines(m *manifest.Manifest, src, shimRel string) ([]string, string, error) {
	switch m.Lang {
	case "js":
		lines, err := jsLines(m, src, shimRel)
		return lines, "//", err
	case "py":
		return pyLines(m, shimRel), "#", nil
	case "rb":
		return rbLines(m, shimRel), "#", nil
	case "php":
		lines, err := phpLines(m, src, shimRel)
		return lines, "//", err
	case "java", "kt", "cs", "c", "cpp", "rs":
		return nil, "//", nil // guards at method entry, see insertGuards
	}
	return nil, "", fmt.Errorf("language %q: %w", m.Lang, ErrUnsupported)
}

func pyLines(m *manifest.Manifest, shimRel string) []string {
	parts := strings.Split(strings.TrimPrefix(shimRel, "./"), "/")
	quoted := make([]string, len(parts))
	for i, p := range parts {
		quoted[i] = fmt.Sprintf("%q", p)
	}
	lines := []string{
		"import importlib.util as __ga_util, os as __ga_os",
		fmt.Sprintf("__ga_spec = __ga_util.spec_from_file_location(\"go_anything_shim\", __ga_os.path.join(__ga_os.path.dirname(__ga_os.path.abspath(__file__)), %s))", strings.Join(quoted, ", ")),
		"__ga_mod = __ga_util.module_from_spec(__ga_spec)",
		"__ga_spec.loader.exec_module(__ga_mod)",
	}
	for _, e := range m.Exports {
		lines = append(lines, fmt.Sprintf("%s = __ga_mod.bind(%q, %s)", e.Name, e.Name, e.Name))
	}
	return lines
}

func rbLines(m *manifest.Manifest, shimRel string) []string {
	var top []string
	var owners []string
	byOwner := map[string][]string{}
	for _, e := range m.Exports {
		if e.Owner == "" {
			top = append(top, ":"+e.Name)
			continue
		}
		if _, ok := byOwner[e.Owner]; !ok {
			owners = append(owners, e.Owner)
		}
		byOwner[e.Owner] = append(byOwner[e.Owner], ":"+e.Name)
	}
	lines := []string{fmt.Sprintf("require File.expand_path(%q, __dir__)", strings.TrimPrefix(shimRel, "./"))}
	if len(top) > 0 {
		lines = append(lines, fmt.Sprintf("GoAnything.bind([%s])", strings.Join(top, ", ")))
	}
	for _, o := range owners {
		lines = append(lines, fmt.Sprintf("GoAnything.bind_module(%s, [%s])", o, strings.Join(byOwner[o], ", ")))
	}
	return lines
}

// phpOrigPrefix is what enable puts in front of the name of a renamed original.
const phpOrigPrefix = "__ga_orig_"

// phpDecl matches the declaration of a global function named name.
func phpDecl(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^([ \t]*(?:(?:final|abstract)\s+)*function\s+&?\s*)` + regexp.QuoteMeta(name) + `(\s*\()`)
}

var phpRenamed = regexp.MustCompile(`(function\s+&?\s*)` + phpOrigPrefix)

// renameOriginals applies the edits enable makes to the original outside its
// block. Only PHP has any: a function cannot be redeclared, so each export is
// renamed to __ga_orig_<name> and the block declares a wrapper under the old name.
func renameOriginals(m *manifest.Manifest, src []byte) ([]byte, error) {
	if m.Lang != "php" {
		return append([]byte(nil), src...), nil
	}
	out := string(src)
	for _, e := range m.Exports {
		re := phpDecl(e.Name)
		if len(re.FindAllStringIndex(out, -1)) != 1 {
			return nil, fmt.Errorf("%s is not declared exactly once as a global function in %s: %w", e.Name, m.Unit, ErrCannotRebind)
		}
		if len(e.Mutates) > 0 {
			return nil, fmt.Errorf("%s changes its arguments (%s) and PHP wrappers cannot pass references on: %w", e.Name, strings.Join(e.Mutates, ", "), ErrCannotRebind)
		}
		out = re.ReplaceAllString(out, "${1}"+phpOrigPrefix+e.Name+"${2}")
	}
	if i, j := strings.LastIndex(out, "<?php"), strings.LastIndex(out, "?>"); j > i {
		return nil, fmt.Errorf("%s ends outside PHP mode (a closing ?> tag); remove the tag, then enable again: %w", m.Unit, ErrCannotRebind)
	}
	return []byte(out), nil
}

// restoreOriginals undoes renameOriginals on a file whose block was removed.
func restoreOriginals(lang string, data []byte) []byte {
	if lang != "php" {
		return data
	}
	return phpRenamed.ReplaceAll(data, []byte("${1}"))
}

func phpLines(m *manifest.Manifest, _, shimRel string) ([]string, error) {
	rel := strings.TrimPrefix(shimRel, "./")
	lines := []string{fmt.Sprintf("require_once __DIR__ . %q;", "/"+rel)}
	for _, e := range m.Exports {
		lines = append(lines, fmt.Sprintf("function %s(...$args) { return \\GoAnything::dispatch(%q, $args, function () use ($args) { return %s%s(...$args); }); }",
			e.Name, e.Name, phpOrigPrefix, e.Name))
	}
	return lines, nil
}

// declKind says how name is declared in a JavaScript source: "function", "let"
// (let or var), "const", or "" when no declaration is found.
func declKind(src, name string) string {
	q := regexp.QuoteMeta(name)
	switch {
	case regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:async\s+)?function\s*\*?\s*` + q + `\b`).MatchString(src):
		return "function"
	case regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:let|var)\s+` + q + `\b`).MatchString(src):
		return "let"
	case regexp.MustCompile(`(?m)^\s*(?:export\s+)?const\s+` + q + `\b`).MatchString(src):
		return "const"
	}
	return ""
}

func jsLines(m *manifest.Manifest, src, shimRel string) ([]string, error) {
	esm := m.ModuleKind != "cjs"
	var lines []string
	if esm {
		lines = append(lines, fmt.Sprintf("import { __gaBind } from %q;", shimRel))
	} else {
		lines = append(lines, fmt.Sprintf("const { __gaBind } = require(%q);", shimRel))
	}
	for _, e := range m.Exports {
		opts := ""
		if e.Async {
			opts = ", { async: true }"
		}
		kind := declKind(src, e.Name)
		switch {
		case esm && (kind == "function" || kind == "let"):
			lines = append(lines, fmt.Sprintf("%s = __gaBind(%q, %s%s);", e.Name, e.Name, e.Name, opts))
		case esm && kind == "const":
			return nil, fmt.Errorf("%s is declared with const (`export const %s`) and a constant cannot be rebound: change it to `export function` or `export let`, then enable again: %w", e.Name, e.Name, ErrCannotRebind)
		case esm:
			return nil, fmt.Errorf("%s has no function or let declaration in %s (a re-export or default export cannot be rebound): %w", e.Name, m.Unit, ErrCannotRebind)
		case kind == "function" || kind == "let":
			lines = append(lines, fmt.Sprintf("%s = __gaBind(%q, %s%s);", e.Name, e.Name, e.Name, opts),
				fmt.Sprintf("module.exports.%s = %s;", e.Name, e.Name))
		case kind == "" && moduleExportsIsAFunction(src):
			// module.exports = function () {}: the module is the function, so rebind the module.
			lines = append(lines, fmt.Sprintf("{ const __ga_orig = module.exports; module.exports = __gaBind(%q, __ga_orig%s); Object.assign(module.exports, __ga_orig); }", e.Name, opts))
		default:
			lines = append(lines, fmt.Sprintf("module.exports.%s = __gaBind(%q, module.exports.%s%s);", e.Name, e.Name, e.Name, opts))
		}
	}
	return lines, nil
}

var moduleFnRE = regexp.MustCompile(`(?m)^\s*module\.exports\s*=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*=>|[A-Za-z_$][\w$]*\s*=>)`)

// moduleExportsIsAFunction reports whether the source assigns a function to module.exports.
func moduleExportsIsAFunction(src string) bool { return moduleFnRE.MatchString(src) }
