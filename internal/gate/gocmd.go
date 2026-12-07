package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/process"
)

// runGo runs the go tool in dir.
func runGo(ctx context.Context, dir string, env []string, args ...string) (stdout, stderr []byte, err error) {
	return runProgram(ctx, "go", dir, env, args...)
}

func runProgram(ctx context.Context, program, dir string, env []string, args ...string) (stdout, stderr []byte, err error) {
	res, err := process.Run(ctx, process.Spec{Name: program, Args: args, Dir: dir, Env: env, Timeout: process.DefaultTimeout * 3})
	return res.Stdout, res.Stderr, err
}

// lastLines trims text to its last n lines, or describes err when text is empty.
func lastLines(text string, err error, n int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		var ee *process.ExitError
		if errors.As(err, &ee) && ee.Stderr != "" {
			text = ee.Stderr
		} else {
			return err.Error()
		}
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// goTestEvent is one line of `go test -json`.
type goTestEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
	Output  string `json:"Output"`
}

// testReport is what a `go test -json` run said.
type testReport struct {
	passed, skipped int
	failed          []string // failing test names or packages
	buildFailed     bool
}

func parseTestJSON(data []byte) testReport {
	var rep testReport
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var ev goTestEvent
		if err := dec.Decode(&ev); err != nil {
			break
		}
		switch ev.Action {
		case "pass":
			if ev.Test != "" {
				rep.passed++
			}
		case "skip":
			if ev.Test != "" {
				rep.skipped++
			}
		case "fail":
			name := ev.Test
			if name == "" {
				name = ev.Package
			}
			rep.failed = append(rep.failed, name)
		case "output":
			if strings.Contains(ev.Output, "[build failed]") || strings.Contains(ev.Output, "[setup failed]") {
				rep.buildFailed = true
			}
		}
	}
	return rep
}

func (r *run) checkTests(ctx context.Context) {
	stdout, stderr, err := r.goCmd(ctx, "test", "-json", "-count=1", "./"+r.name+"/...")
	rep := parseTestJSON(stdout)
	asserts, aerr := countAsserts(r.unitDir)
	if aerr != nil {
		r.fail(CheckTests, aerr.Error(), "fix the syntax of the test files")
		return
	}
	r.out.TestCount, r.out.AssertSeen = rep.passed, asserts
	switch {
	case err != nil && len(rep.failed) == 0:
		r.fail(CheckTests, "go test failed: "+lastLines(string(stderr), err, 6), "fix the compile errors, then run go test again")
		return
	case len(rep.failed) > 0 || rep.buildFailed:
		r.fail(CheckTests, "failing tests: "+strings.Join(uniq(rep.failed), ", "), "make the tests pass; do not delete them")
		return
	case rep.passed == 0:
		r.fail(CheckTests, fmt.Sprintf("no test ran (%d skipped); a placeholder skip is not a test", rep.skipped), "write tests in port_test.go that pass for the port")
		return
	}
	st, ok, serr := ReadState(r.unitDir)
	if serr != nil {
		r.fail(CheckTests, serr.Error(), "fix or replace "+StateFile)
		return
	}
	if ok && !r.o.AcceptSmallerTests && (rep.passed < st.Tests || asserts < st.Asserts) {
		r.fail(CheckTests, fmt.Sprintf("the test suite shrank: %d tests and %d assertions, the last passing gate had %d and %d", rep.passed, asserts, st.Tests, st.Asserts),
			"restore the removed tests, or run `gate --accept-smaller-tests` only on the user's word")
		return
	}
	r.pass(CheckTests, fmt.Sprintf("%d tests passed (%d skipped), %d assertions", rep.passed, rep.skipped, asserts))
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

var assertMethods = map[string]bool{"Error": true, "Errorf": true, "Fatal": true, "Fatalf": true, "Fail": true, "FailNow": true}

// countAsserts counts assertion calls (t.Error, t.Fatalf, ...) in the unit's test files.
func countAsserts(unitDir string) (int, error) {
	entries, err := os.ReadDir(unitDir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(unitDir, e.Name()), nil, 0)
		if err != nil {
			return 0, fmt.Errorf("parse %s: %w", e.Name(), err)
		}
		ast.Inspect(f, func(nd ast.Node) bool {
			if call, ok := nd.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && assertMethods[sel.Sel.Name] {
					n++
				}
			}
			return true
		})
	}
	return n, nil
}

// checkGofmt runs the formatter the way `gofmt -l` does, in process.
func (r *run) checkGofmt() {
	var bad []string
	for _, f := range r.portDirs.allGo {
		src, err := os.ReadFile(f)
		if err != nil {
			r.fail(CheckGofmt, err.Error(), "")
			return
		}
		out, err := format.Source(src)
		rel, _ := filepath.Rel(r.unitDir, f)
		if err != nil {
			bad = append(bad, filepath.ToSlash(rel)+" (does not parse)")
			continue
		}
		if !bytes.Equal(src, out) {
			bad = append(bad, filepath.ToSlash(rel))
		}
	}
	if len(bad) > 0 {
		r.fail(CheckGofmt, "gofmt -l lists "+strings.Join(bad, ", "), "run gofmt -w on the unit directory")
		return
	}
	r.pass(CheckGofmt, fmt.Sprintf("gofmt -l is empty (%d files)", len(r.portDirs.allGo)))
}
