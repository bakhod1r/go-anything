package obligations

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
)

func writeRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	repo := t.TempDir()
	for name, text := range files {
		p := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

func TestScanFindsEachFamily(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, file, src, want string
	}{
		{"argparse flag", "a.py", `p.add_argument("--twice", action="store_true")`, "flag:--twice"},
		{"argparse positional is not a flag", "a.py", `p.add_argument("text")`, ""},
		{"argparse command", "a.py", `sub.add_parser("slug")`, "command:slug"},
		{"commander option", "a.js", `program.option('--force', 'x')`, "flag:--force"},
		{"yargs bare name", "a.js", `yargs.option('verbose', {})`, "flag:--verbose"},
		{"express route", "a.js", `app.get('/slug/:text', h)`, "route:GET /slug/:text"},
		{"flask route", "a.py", `@app.route("/x", methods=["POST"])`, "route:POST /x"},
		{"fastapi route", "a.py", `@app.get("/y")`, "route:GET /y"},
		{"laravel route", "a.php", `Route::post('/z', fn)`, "route:POST /z"},
		{"spring route", "A.java", `@GetMapping("/s")`, "route:GET /s"},
		{"axum route", "a.rs", `.route("/r", get(h))`, "route:GET /r"},
		{"node env", "a.js", `const x = process.env.WEBHOOK_URL`, "env:WEBHOOK_URL"},
		{"python env", "a.py", `os.environ.get("GREETING", "Hello")`, "env:GREETING"},
		{"exit code", "a.py", `sys.exit(2)`, "fail:a.py:exit 2"},
		{"exit zero is not a failure", "a.py", `sys.exit(0)`, ""},
		{"comment is skipped", "a.py", `# sys.exit(3)`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := writeRepo(t, map[string]string{tc.file: tc.src + "\n"})
			found, err := Scan(repo)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(found) != 0 {
					t.Errorf("found %+v", found)
				}
				return
			}
			if len(found) != 1 || found[0].ID != tc.want || found[0].Line != 1 {
				t.Errorf("found %+v, want %s", found, tc.want)
			}
		})
	}
}

func TestScanSkipsTestsAndGeneratedDirs(t *testing.T) {
	t.Parallel()
	repo := writeRepo(t, map[string]string{
		"test_a.py": "sys.exit(9)\n", "go/x.py": "sys.exit(8)\n", "node_modules/m/i.js": "process.exit(7)\n", "real.py": "sys.exit(2)\n",
	})
	found, err := Scan(repo)
	if err != nil || len(found) != 1 || found[0].ID != "fail:real.py:exit 2" {
		t.Errorf("found %+v, %v", found, err)
	}
}

func TestRouteMatches(t *testing.T) {
	t.Parallel()
	tests := []struct {
		tmpl, path string
		want       bool
	}{
		{"/slug/:text", "/slug/abc", true}, {"/slug/:text", "/slug/", false}, {"/users/{id}/x", "/users/4/x", true},
		{"/a", "/a/", true}, {"/a", "/b", false}, {"/a.b", "/aXb", false},
	}
	for _, tc := range tests {
		if got := routeMatches(tc.tmpl, tc.path); got != tc.want {
			t.Errorf("routeMatches(%q, %q) = %v", tc.tmpl, tc.path, got)
		}
	}
}

func TestRefreshResolveAndBlocking(t *testing.T) {
	t.Parallel()
	repo := writeRepo(t, map[string]string{
		"a.py":                   "sys.exit(2)\nos.getenv(\"X\")\n",
		"go/app/cases/c001.json": `{"kind":"cli","exit":2}`,
	})
	reg, err := Refresh(repo, true)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, o := range reg.Items {
		status[o.ID] = o.Status
	}
	if status["fail:a.py:exit 2"] != StatusCovered || status["env:X"] != StatusOpen {
		t.Fatalf("statuses %v", status)
	}
	lg := &audit.Log{Path: filepath.Join(repo, "go", "audit.jsonl"), Now: func() time.Time { return time.Unix(0, 0) }, Version: "t"}
	if _, err = Resolve(repo, "env:X", StatusWaived, "  ", lg); !errors.Is(err, ErrNoReason) {
		t.Errorf("no reason: %v", err)
	}
	if _, err = Resolve(repo, "env:nope", StatusWaived, "why", lg); !errors.Is(err, ErrUnknownID) {
		t.Errorf("unknown id: %v", err)
	}
	if _, err = Resolve(repo, "env:X", "covered", "why", lg); !errors.Is(err, ErrBadStatus) {
		t.Errorf("bad status: %v", err)
	}
	adr, err := Resolve(repo, "env:X", StatusWaived, "not needed", lg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(repo, "go", adr)); err != nil {
		t.Errorf("ADR missing: %v", err)
	}
	reg, err = Refresh(repo, true)
	if err != nil || len(reg.Blocking()) != 0 {
		t.Errorf("after the waive: %+v, %v", reg.Blocking(), err)
	}
}
