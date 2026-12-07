package layout

import (
	"path/filepath"
	"strings"
	"unicode"
)

// GoDirName is the directory inside a repo that holds everything we write.
const GoDirName = "go"

// GoDir returns <repo>/go.
func GoDir(repo string) string { return filepath.Join(repo, GoDirName) }

// AuditFile returns <repo>/go/audit.jsonl.
func AuditFile(repo string) string { return filepath.Join(GoDir(repo), "audit.jsonl") }

// UnitDir returns <repo>/go/<name> for a unit package name from UnitName.
func UnitDir(repo, name string) string { return filepath.Join(GoDir(repo), name) }

// UnitName turns a unit path such as "src/Slug-Utils.ts" into its package
// directory name "src_slug_utils": the path without extension, lower case, with
// every run of non-alphanumeric characters collapsed to one underscore. A
// leading digit gets a "u" prefix so the result is a valid Go identifier.
func UnitName(unit string) string {
	unit = filepath.ToSlash(unit)
	if ext := filepath.Ext(unit); ext != "" {
		unit = strings.TrimSuffix(unit, ext)
	}
	var b strings.Builder
	pendingSep := false
	for _, r := range strings.ToLower(unit) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingSep && b.Len() > 0 {
				b.WriteByte('_')
			}
			pendingSep = false
			b.WriteRune(r)
			continue
		}
		pendingSep = true
	}
	name := b.String()
	if name == "" {
		return "unit"
	}
	if unicode.IsDigit(rune(name[0])) {
		return "u" + name
	}
	return name
}
