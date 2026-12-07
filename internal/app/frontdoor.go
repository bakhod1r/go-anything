package app

import (
	"bytes"
	"context"
	_ "embed" // the generated program's templates
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/process"
)

//go:embed tmpl/main.go.txt
var tmplMain string

//go:embed tmpl/exec.go.txt
var tmplExec string

//go:embed tmpl/none.go.txt
var tmplNone string

//go:embed tmpl/routes_gen.go.txt
var tmplRoutes string

// ErrBuild reports a front-door that did not compile.
var ErrBuild = errors.New("the front-door did not build")

var badModuleChars = regexp.MustCompile(`[^a-z0-9._~-]+`)

// ensureModule returns the module path of <repo>/go, creating a minimal go.mod when there is none.
func ensureModule(repo string) (string, error) {
	path := filepath.Join(layout.GoDir(repo), "go.mod")
	data, err := os.ReadFile(path) //nolint:gosec // our own go.mod
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if m, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
				return strings.TrimSpace(m), nil
			}
		}
		return "", fmt.Errorf("%s has no module line", path)
	}
	base := strings.Trim(badModuleChars.ReplaceAllString(strings.ToLower(filepath.Base(repo)), "-"), "-.")
	if base == "" {
		base = "repo"
	}
	mod := "goanything.local/" + base
	if err := os.MkdirAll(layout.GoDir(repo), 0o755); err != nil {
		return "", err
	}
	if err := fsutil.WriteFileAtomic(path, []byte("module "+mod+"\n\ngo 1.23\n"), 0o644); err != nil {
		return "", err
	}
	return mod, nil
}

// GenerateFrontDoor writes go/app/{main,exec,none,routes_gen}.go from app.json and wire.json.
func GenerateFrontDoor(repo string) error {
	wf, err := ReadWire(repo)
	if err != nil {
		return err
	}
	return generateFrontDoor(repo, wf)
}

func generateFrontDoor(repo string, wf *WireFile) error {
	cfgData, err := os.ReadFile(ConfigPath(repo)) //nolint:gosec // our own config
	if err != nil {
		return ErrNotRecorded
	}
	wireData, err := json.Marshal(wf)
	if err != nil {
		return fmt.Errorf("encode wire: %w", err)
	}
	cfgCompact := new(bytes.Buffer)
	if err = json.Compact(cfgCompact, cfgData); err != nil {
		return fmt.Errorf("app.json: %w", err)
	}
	mod, err := ensureModule(repo)
	if err != nil {
		return err
	}
	set := map[string]bool{}
	for _, r := range wf.CLI {
		set[r.Unit] = true
	}
	for _, r := range wf.HTTP {
		set[r.Unit] = true
	}
	var units []string
	for u := range set {
		units = append(units, u)
	}
	sort.Strings(units)
	t, err := template.New("routes").Parse(tmplRoutes)
	if err != nil {
		return err
	}
	var routes bytes.Buffer
	if err := t.Execute(&routes, map[string]any{
		"Module": mod, "Units": units, "Config": strconv.Quote(cfgCompact.String()), "Wire": strconv.Quote(string(wireData)),
	}); err != nil {
		return fmt.Errorf("render routes: %w", err)
	}
	dir := Dir(repo)
	for name, body := range map[string][]byte{
		"main.go": []byte(tmplMain), "exec.go": []byte(tmplExec), "none.go": []byte(tmplNone), "routes_gen.go": routes.Bytes(),
	} {
		if err := fsutil.WriteFileAtomic(filepath.Join(dir, name), body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// BuildFrontDoor generates and compiles the front-door. With lifted it builds with the
// lifted tag, which leaves out every way to run the original, into go/bin/app-lifted.
func BuildFrontDoor(ctx context.Context, repo string, lifted bool) (string, error) {
	wf, err := ReadWire(repo)
	if err != nil {
		return "", err
	}
	return buildWith(ctx, repo, wf, lifted)
}

// buildWith generates and compiles the front-door for the wire table wf, which need not be on disk yet.
func buildWith(ctx context.Context, repo string, wf *WireFile, lifted bool) (string, error) {
	if err := generateFrontDoor(repo, wf); err != nil {
		return "", err
	}
	out := BinPath(repo)
	args := []string{"build", "-trimpath"}
	if lifted {
		out = LiftedBinPath(repo)
		args = append(args, "-tags", "lifted")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", err
	}
	args = append(args, "-o", out, "./app")
	env := append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-buildvcs=false", "GOWORK=off")
	_, err := process.Run(ctx, process.Spec{Name: "go", Args: args, Dir: layout.GoDir(repo), Env: env})
	var ee *process.ExitError
	if errors.As(err, &ee) {
		return "", fmt.Errorf("%w: %s", ErrBuild, tail(ee.Stderr, 25))
	}
	if err != nil {
		return "", err
	}
	return out, nil
}

func tail(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
