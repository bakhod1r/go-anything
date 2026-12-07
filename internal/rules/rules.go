package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/layout"
)

// File is the name of the rules file inside <repo>/go.
const File = "RULES.md"

// ErrEmpty reports a rule with no text.
var ErrEmpty = errors.New("a rule needs some text")

const header = "# Rules\n\nCorrected behavior that every later port in this repo keeps. One rule per line.\n\n"

// Path returns <repo>/go/RULES.md.
func Path(repo string) string { return filepath.Join(layout.GoDir(repo), File) }

// List returns the rules of the repo in file order. A missing file has no rules.
func List(repo string) ([]string, error) {
	data, err := os.ReadFile(Path(repo))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read rules: %w", err)
	}
	return parse(string(data)), nil
}

func parse(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if rule, ok := strings.CutPrefix(strings.TrimRight(line, " \t\r"), "- "); ok && strings.TrimSpace(rule) != "" {
			out = append(out, strings.TrimSpace(rule))
		}
	}
	return out
}

// Add appends a rule. It reports false, and changes nothing, when the rule is
// already listed. Line breaks inside the text become spaces.
func Add(repo, rule string) (added bool, err error) {
	rule = strings.Join(strings.Fields(rule), " ")
	if rule == "" {
		return false, ErrEmpty
	}
	cur, err := List(repo)
	if err != nil {
		return false, err
	}
	for _, r := range cur {
		if r == rule {
			return false, nil
		}
	}
	text := header
	if data, rerr := os.ReadFile(Path(repo)); rerr == nil {
		text = strings.TrimRight(string(data), "\n") + "\n"
	}
	text += "- " + rule + "\n"
	if err := os.MkdirAll(layout.GoDir(repo), 0o755); err != nil {
		return false, fmt.Errorf("add rule: %w", err)
	}
	if err := fsutil.WriteFileAtomic(Path(repo), []byte(text), 0o644); err != nil {
		return false, err
	}
	return true, nil
}
