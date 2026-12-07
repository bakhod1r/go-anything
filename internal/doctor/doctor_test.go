//go:build unix

package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeTool(t *testing.T, dir, name, out string) {
	t.Helper()
	script := "#!/bin/sh\necho '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRunWithFakePath(t *testing.T) {
	dir := t.TempDir()
	fakeTool(t, dir, "node", "v99.1.0")
	fakeTool(t, dir, "gofmt", "unused")
	t.Setenv("PATH", dir)

	items := Run(context.Background(), DefaultEnv())
	want := []string{"node", "python3", "php", "ruby", "java", "kotlinc", "dotnet", "cc", "c++", "cargo", "gofmt", "staticcheck"}
	if len(items) != len(want) {
		t.Fatalf("got %d items", len(items))
	}
	for i, it := range items {
		if it.Name != want[i] {
			t.Errorf("item %d = %s, want %s", i, it.Name, want[i])
		}
		switch it.Name {
		case "node":
			if !it.Found || it.Version != "v99.1.0" || it.Fix != "" {
				t.Errorf("node: %+v", it)
			}
		case "gofmt":
			if !it.Found || it.Version != "" {
				t.Errorf("gofmt: %+v", it)
			}
		default:
			if it.Found || it.Fix == "" {
				t.Errorf("%s should be missing with a fix: %+v", it.Name, it)
			}
		}
	}
	if MissingRequired(items) {
		t.Error("gofmt is present; nothing required is missing")
	}
}

func TestMissingRequired(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if !MissingRequired(Run(context.Background(), DefaultEnv())) {
		t.Fatal("gofmt missing should be reported")
	}
}

func TestVersionFromStderr(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'openjdk 21.0.1' >&2\n"
	if err := os.WriteFile(filepath.Join(dir, "java"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, it := range Run(context.Background(), DefaultEnv()) {
		if it.Name == "java" && it.Version != "openjdk 21.0.1" {
			t.Fatalf("java version = %q", it.Version)
		}
	}
}

func TestFakeEnv(t *testing.T) {
	t.Parallel()
	env := Env{
		LookPath: func(string) (string, error) { return "/bin/x", nil },
		Version:  func(context.Context, string, []string) string { return "1.0" },
	}
	for _, it := range Run(context.Background(), env) {
		if !it.Found || it.Path != "/bin/x" {
			t.Errorf("%+v", it)
		}
	}
}

func TestAgentItemsFollowTheHome(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := Env{
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Version:  func(context.Context, string, []string) string { return "" },
	}
	agents := func() map[string]Item {
		out := map[string]Item{}
		for _, it := range Run(context.Background(), env) {
			if len(it.Name) > 6 && it.Name[:6] == "agent-" {
				out[it.Name] = it
			}
		}
		return out
	}
	if got := agents(); len(got) != 0 {
		t.Fatalf("a doctor without a home listed agents: %v", got)
	}
	env.Home = home
	got := agents()
	if len(got) != 5 {
		t.Fatalf("got %d agent items, want 5", len(got))
	}
	if it := got["agent-cursor"]; it.Found || it.Fix != "go-anything setup --agent cursor" || it.Required {
		t.Errorf("agent-cursor = %+v", it)
	}
	p := filepath.Join(home, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"mcpServers":{"go-anything":{}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if it := agents()["agent-cursor"]; !it.Found || it.Fix != "" {
		t.Errorf("agent-cursor after setup = %+v", it)
	}
}

func TestAToolWhoseVersionFailsIsNotFound(t *testing.T) {
	t.Parallel()
	env := Env{
		LookPath: func(name string) (string, error) { return "/shim/" + name, nil },
		Version: func(_ context.Context, path string, _ []string) string {
			if path == "/shim/cargo" {
				return "" // the rustup shim with no toolchain installed
			}
			return "1.0"
		},
	}
	for _, it := range Run(context.Background(), env) {
		switch it.Name {
		case "cargo":
			if it.Found || !strings.Contains(it.Fix, "fails") || it.Path == "" {
				t.Errorf("cargo = %+v, want not found with a fix that says --version fails", it)
			}
		case "gofmt":
			if !it.Found {
				t.Errorf("gofmt has no version probe and must stay found: %+v", it)
			}
		}
	}
}

func TestProbeVersionIgnoresAFailingTool(t *testing.T) {
	t.Parallel()
	if got := probeVersion(context.Background(), "/bin/sh", []string{"-c", "echo oops >&2; exit 3"}); got != "" {
		t.Errorf("probeVersion of a failing tool = %q", got)
	}
	if got := probeVersion(context.Background(), "/bin/sh", []string{"-c", "echo v9"}); got != "v9" {
		t.Errorf("probeVersion = %q", got)
	}
}
