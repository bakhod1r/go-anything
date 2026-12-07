//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type replayOut struct {
	Cases        int     `json:"cases"`
	Passed       int     `json:"passed"`
	Fallbacks    int     `json:"fallbacks"`
	FallbackRate float64 `json:"fallback_rate"`
}

func replayJSON(t *testing.T, repo string) (replayOut, result) {
	t.Helper()
	r := ga(t, "--json", "app", "replay", repo)
	var out replayOut
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("replay output %q: %v", r.stdout, err)
	}
	return out, r
}

// portFile copies a known-good port and its test into a unit directory.
func portFile(t *testing.T, unitDir, port string) {
	t.Helper()
	for src, dst := range map[string]string{port + ".go": "port.go", port + "_test.go": "port_test.go"} {
		data, err := os.ReadFile(filepath.Join("..", "testdata", "ports", filepath.FromSlash(src)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(unitDir, dst), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func openObligations(t *testing.T, repo string) []string {
	t.Helper()
	var reg struct {
		Items []struct {
			ID, Status string
		} `json:"obligations"`
	}
	r := ga(t, "--json", "obligations", repo, "--evidence").must(t)
	if err := json.Unmarshal([]byte(r.stdout), &reg); err != nil {
		t.Fatal(err)
	}
	var open []string
	for _, o := range reg.Items {
		if o.Status == "open" {
			open = append(open, o.ID)
		}
	}
	return open
}

func TestAppCLILifecycle(t *testing.T) {
	need(t, "python3")
	need(t, "go")
	repo := project(t, "py-cli")
	ga(t, "app", "record", repo, "--cli", "--cases", filepath.Join(repo, "cases.txt"), "--", "python3", "cli.py").must(t)
	if entries, err := os.ReadDir(filepath.Join(repo, "go", "app", "cases")); err != nil || len(entries) != 6 {
		t.Fatalf("cases: %d, %v", len(entries), err)
	}

	t.Run("drift is 0, then 1 after an edit of the original", func(t *testing.T) {
		if r := ga(t, "app", "drift", repo).must(t); !strings.Contains(r.stdout, "0 of 6") {
			t.Fatalf("drift:\n%s", r.stdout)
		}
		cli := filepath.Join(repo, "cli.py")
		orig := mustRead(t, cli)
		if err := os.WriteFile(cli, []byte(strings.Replace(string(orig), `"saved "`, `"stored "`, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		r := ga(t, "app", "drift", repo)
		if r.code != 1 || !strings.Contains(r.stdout, "1 of 6") {
			t.Errorf("drift after the edit: %+v", r)
		}
		if err := os.WriteFile(cli, orig, 0o644); err != nil {
			t.Fatal(err)
		}
	})

	unitDir := filepath.Join(repo, "go", "textkit")
	ga(t, "bridge", repo, "textkit.py").must(t)
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir).must(t)

	t.Run("wire refuses a unit that has not passed the gate", func(t *testing.T) {
		ga(t, "app", "front-door", repo).must(t)
		portFile(t, unitDir, "py-cli/good")
		if r := ga(t, "app", "wire", repo, "--unit", "textkit", "--fn", "slugify", "--argv", "slug {}"); r.code != 1 || !strings.Contains(r.err, "gate") {
			t.Errorf("wire before the gate: %+v", r)
		}
	})
	ga(t, "gate", unitDir).must(t)

	t.Run("replay is 100% at 100% fallback, and wire lowers the fallback", func(t *testing.T) {
		before, _ := replayJSON(t, repo)
		if before.Passed != 6 || before.Fallbacks != 6 {
			t.Fatalf("before wiring: %+v", before)
		}
		ga(t, "app", "wire", repo, "--unit", "textkit", "--fn", "slugify", "--argv", "slug {}").must(t)
		ga(t, "app", "wire", repo, "--unit", "textkit", "--fn", "shout", "--argv", "shout {}").must(t)
		after, _ := replayJSON(t, repo)
		if after.Passed != 6 || after.Fallbacks >= before.Fallbacks || after.Fallbacks != 5 {
			t.Errorf("after wiring: %+v", after)
		}
	})

	t.Run("lift refuses while cases fall back", func(t *testing.T) {
		if r := ga(t, "app", "lift", repo); r.code != 1 || !strings.Contains(r.err, "fall back") {
			t.Errorf("lift: %+v", r)
		}
	})

	t.Run("lift passes when everything is wired and the obligations are settled", func(t *testing.T) {
		lift := filepath.Join(repo, "lift-cases.txt")
		if err := os.WriteFile(lift, []byte("slug \"A b\"\nshout hey\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ga(t, "app", "record", repo, "--cli", "--cases", lift, "--", "python3", "cli.py").must(t)
		if got, _ := replayJSON(t, repo); got.Passed != 2 || got.Fallbacks != 0 {
			t.Fatalf("replay: %+v", got)
		}
		if r := ga(t, "obligations", repo, "--check"); r.code != 1 {
			t.Fatalf("--check passed with open obligations: %+v", r)
		}
		if r := ga(t, "obligations", "waive", repo, "command:count"); r.code != 2 {
			t.Errorf("waive without a reason: %+v", r)
		}
		if r := ga(t, "app", "lift", repo); r.code != 1 || !strings.Contains(r.err, "obligations") {
			t.Errorf("lift with open obligations: %+v", r)
		}
		for _, id := range openObligations(t, repo) {
			ga(t, "obligations", "waive", repo, id, "--reason", "the slimmed port does not offer it").must(t)
		}
		adrs, err := os.ReadDir(filepath.Join(repo, "go", "decisions"))
		if err != nil || len(adrs) == 0 {
			t.Fatalf("no ADRs: %v", err)
		}
		ga(t, "obligations", repo, "--check").must(t)
		r := ga(t, "app", "lift", repo).must(t)
		if !strings.Contains(r.stdout, "no original reachable") {
			t.Errorf("lift:\n%s", r.stdout)
		}
		if _, err := os.Stat(filepath.Join(repo, "go", "bin", "app-lifted")); err != nil {
			t.Error(err)
		}
	})
}

func TestAppHTTPLifecycle(t *testing.T) {
	need(t, "node")
	need(t, "go")
	repo := project(t, "js-server")
	ga(t, "app", "record", repo, "--http", "--start", "node server.js", "--requests", filepath.Join(repo, "requests.jsonl"),
		"--fresh", "--effects", "http", "--effect-env", "WEBHOOK_URL=http-url").must(t)
	for _, u := range []string{"slug", "order"} {
		ga(t, "bridge", repo, u+".js").must(t)
		dir := filepath.Join(repo, "go", u)
		ga(t, "build", dir).must(t)
		ga(t, "record", dir).must(t)
		portFile(t, dir, "js-server/"+u+"_good")
		ga(t, "gate", dir).must(t)
	}
	ga(t, "app", "front-door", repo).must(t)
	if got, _ := replayJSON(t, repo); got.Passed != 6 || got.Fallbacks != 6 {
		t.Fatalf("unwired replay: %+v", got)
	}
	ga(t, "app", "wire", repo, "--unit", "slug", "--fn", "slugify", "--route", "GET /slug/{}", "--json-key", "slug").must(t)
	if got, _ := replayJSON(t, repo); got.Passed != 6 || got.Fallbacks != 4 {
		t.Errorf("slug wired: %+v", got)
	}

	t.Run("dropping the webhook fails replay", func(t *testing.T) {
		ga(t, "app", "wire", repo, "--unit", "order", "--fn", "orderTotal", "--route", "POST /order", "--body", "item,qty",
			"--json-key", "total", "--status", "201").must(t)
		got, r := replayJSON(t, repo)
		if r.code != 1 || got.Passed != 5 {
			t.Errorf("replay with the wired order route: %+v %+v", got, r)
		}
		text := ga(t, "app", "replay", repo)
		if !strings.Contains(text.stdout, "effects") {
			t.Errorf("replay text does not name the effects:\n%s", text.stdout)
		}
	})

	t.Run("obligations list routes, env vars and fail sites, check blocks, waive writes an ADR", func(t *testing.T) {
		r := ga(t, "obligations", repo, "--check")
		if r.code != 1 {
			t.Fatalf("--check: %+v", r)
		}
		for _, want := range []string{"route:GET /slug/:text", "route:POST /order", "env:WEBHOOK_URL", "fail:server.js:exit 1"} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("no %q in\n%s", want, r.stdout)
			}
		}
		ga(t, "obligations", "waive", repo, "fail:server.js:exit 1", "--reason", "a refusal to start cannot be recorded as a request").must(t)
		adrs, err := os.ReadDir(filepath.Join(repo, "go", "decisions"))
		if err != nil || len(adrs) != 1 {
			t.Fatalf("ADRs: %v %v", adrs, err)
		}
		if text := string(mustRead(t, filepath.Join(repo, "go", "decisions", adrs[0].Name()))); !strings.Contains(text, "cannot be recorded") {
			t.Errorf("ADR:\n%s", text)
		}
		if !strings.Contains(string(mustRead(t, filepath.Join(repo, "go", "audit.jsonl"))), "obligations waived") {
			t.Error("the waive is not audited")
		}
	})
}
