package hygiene

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/secrets"
)

// skipDirs are never walked.
var skipDirs = map[string]bool{
	".git": true, "dist": true, ".go-anything": true, "node_modules": true,
}

// tellTale is a string that must not appear outside the files allowed to name it.
type tellTale struct {
	needle  string
	allowed []string // repo-relative paths, slash separated
}

var tellTales = []tellTale{
	{"rust-anything", []string{"README.md", "PLAN.md", "CLAUDE.md", "DECISIONS.md", "docs/STATUS.md", "internal/hygiene/hygiene_test.go"}},
	{"angular-anything", []string{"README.md", "PLAN.md", "CLAUDE.md", "DECISIONS.md", "docs/STATUS.md", "internal/hygiene/hygiene_test.go"}},
	{"erkamyaman", []string{"README.md", "PLAN.md", "CLAUDE.md", "DECISIONS.md", "docs/STATUS.md", "internal/hygiene/hygiene_test.go"}},
	{"sponsor", []string{"PLAN.md", "internal/hygiene/hygiene_test.go"}},
	{"buymeacoffee", []string{"PLAN.md", "internal/hygiene/hygiene_test.go"}},
	{"trendshift", []string{"PLAN.md", "internal/hygiene/hygiene_test.go"}},
	{"coderabbit", []string{"PLAN.md", "internal/hygiene/hygiene_test.go"}},
	{"star-history", []string{"PLAN.md", "internal/hygiene/hygiene_test.go"}},
	{"shields.io", []string{"PLAN.md", "internal/hygiene/hygiene_test.go"}},
}

var requiredFiles = []string{
	"LICENSE", "README.md", "CONTRIBUTING.md", "SECURITY.md", "CODE_OF_CONDUCT.md",
	".github/ISSUE_TEMPLATE/bug_report.yml",
	".github/ISSUE_TEMPLATE/feature_request.yml",
	".github/ISSUE_TEMPLATE/config.yml",
	".github/workflows/ci.yml",
	".github/workflows/release.yml",
	".goreleaser.yaml",
	"llms.txt",
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// walk calls fn for every regular file with its slash-separated relative path.
func walk(t *testing.T, root string, fn func(rel string, abs string)) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			fn(filepath.ToSlash(rel), p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readText(abs string) (string, bool) {
	b, err := os.ReadFile(abs)
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		return "", false
	}
	return string(b), true
}

func isSelf(rel string) bool { return rel == "internal/hygiene/hygiene_test.go" }

func TestRequiredFiles(t *testing.T) {
	root := repoRoot(t)
	for _, f := range requiredFiles {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Errorf("missing required file %s", f)
		}
	}
	// The PR template name differs in case across conventions.
	found := false
	for _, f := range []string{".github/PULL_REQUEST_TEMPLATE.md", ".github/pull_request_template.md"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			found = true
		}
	}
	if !found {
		t.Error("missing pull request template (.github/pull_request_template.md or .github/PULL_REQUEST_TEMPLATE.md)")
	}
}

func TestNoTellTaleText(t *testing.T) {
	root := repoRoot(t)
	walk(t, root, func(rel, abs string) {
		text, ok := readText(abs)
		if !ok {
			return
		}
		lower := strings.ToLower(text)
		for _, tt := range tellTales {
			if !strings.Contains(lower, tt.needle) {
				continue
			}
			allowed := false
			for _, a := range tt.allowed {
				if a == rel {
					allowed = true
				}
			}
			if !allowed {
				t.Errorf("%s contains %q, which is copied or branded text", rel, tt.needle)
			}
		}
	})
}

func TestLeftoverFiles(t *testing.T) {
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && skipDirs[d.Name()] {
			return filepath.SkipDir
		}
		name := d.Name()
		bad := name == "__pycache__" || name == ".DS_Store"
		for _, ext := range []string{".bak", ".orig", ".tmp"} {
			if strings.HasSuffix(name, ext) {
				bad = true
			}
		}
		if bad {
			rel, _ := filepath.Rel(root, p)
			t.Errorf("leftover file or directory %s", filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoSecrets(t *testing.T) {
	root := repoRoot(t)
	sc := secrets.NewScanner(nil)
	walk(t, root, func(rel, abs string) {
		// Test files and fixtures plant fake credentials on purpose.
		if isSelf(rel) || strings.HasSuffix(rel, "_test.go") || strings.HasPrefix(rel, "testdata/") ||
			strings.Contains(rel, "/testdata/") {
			return
		}
		text, ok := readText(abs)
		if !ok {
			return
		}
		// Docs that describe the URL-credentials pattern name it with a placeholder.
		text = strings.ReplaceAll(text, "://user:pass@", "")
		for _, f := range sc.ScanText(text) {
			t.Errorf("%s: %s", rel, f)
		}
	})
}

func modulePath(t *testing.T, root string) (module, goVersion string) {
	t.Helper()
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) == 2 && fields[0] == "module" {
			module = fields[1]
		}
		if len(fields) == 2 && fields[0] == "go" {
			goVersion = fields[1]
		}
	}
	if module == "" || goVersion == "" {
		t.Fatalf("go.mod lacks module (%q) or go (%q)", module, goVersion)
	}
	return module, goVersion
}

var ownRepoRef = regexp.MustCompile(`github\.com/[A-Za-z0-9_.-]+/go-anything\b[A-Za-z0-9_./-]*`)

func TestModulePathConsistent(t *testing.T) {
	root := repoRoot(t)
	module, _ := modulePath(t, root)
	walk(t, root, func(rel, abs string) {
		if isSelf(rel) || strings.HasPrefix(rel, "testdata/") {
			return
		}
		text, ok := readText(abs)
		if !ok {
			return
		}
		for _, ref := range ownRepoRef.FindAllString(text, -1) {
			ref = strings.TrimRight(ref, ".")
			if ref != module && !strings.HasPrefix(ref, module+"/") {
				t.Errorf("%s refers to %q, but go.mod says module %s", rel, ref, module)
			}
		}
	})
}

func TestLicenseIsMIT(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(b)), " ")
	for _, want := range []string{
		"MIT License",
		"Permission is hereby granted, free of charge, to any person obtaining a copy",
		"to deal in the Software without restriction",
		"The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.",
		`THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND`,
		"IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("LICENSE lacks MIT text: %q", want)
		}
	}
}

var mdLink = regexp.MustCompile(`\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

func TestMarkdownLocalLinks(t *testing.T) {
	root := repoRoot(t)
	walk(t, root, func(rel, abs string) {
		if !strings.HasSuffix(rel, ".md") || strings.HasPrefix(rel, "testdata/") {
			return
		}
		text, ok := readText(abs)
		if !ok {
			return
		}
		inFence := false
		for i, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			for _, m := range mdLink.FindAllStringSubmatch(line, -1) {
				target := m[1]
				if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") ||
					strings.HasPrefix(target, "#") || strings.HasPrefix(target, "<") {
					continue
				}
				if j := strings.IndexAny(target, "#?"); j >= 0 {
					target = target[:j]
				}
				var path string
				if strings.HasPrefix(target, "/") {
					path = filepath.Join(root, filepath.FromSlash(target))
				} else {
					path = filepath.Join(filepath.Dir(abs), filepath.FromSlash(target))
				}
				if _, err := os.Stat(path); err != nil {
					t.Errorf("%s:%d links to missing file %s", rel, i+1, m[1])
				}
			}
		}
	})
}

var goVersionLine = regexp.MustCompile(`^\s*(?:-\s*)?go-version(-file)?:\s*['"]?([^'"#\s]+)`)

func TestWorkflowGoVersionMatchesGoMod(t *testing.T) {
	root := repoRoot(t)
	_, goVersion := modulePath(t, root)
	parts := strings.Split(goVersion, ".")
	if len(parts) < 2 {
		t.Fatalf("go.mod go directive %q is not major.minor", goVersion)
	}
	minor := parts[0] + "." + parts[1]
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	for _, f := range files {
		text, ok := readText(f)
		if !ok {
			continue
		}
		name := filepath.Base(f)
		for i, line := range strings.Split(text, "\n") {
			m := goVersionLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			switch {
			case m[1] != "": // go-version-file
				if m[2] != "go.mod" {
					t.Errorf("%s:%d go-version-file is %s, want go.mod", name, i+1, m[2])
				}
			case m[2] != minor && !strings.HasPrefix(m[2], minor+"."):
				t.Errorf("%s:%d go-version %s drifts from go.mod go %s", name, i+1, m[2], goVersion)
			}
		}
	}
}
