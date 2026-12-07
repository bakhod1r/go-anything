package selftest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/gate"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

// Unit is a bridged and recorded unit that a plant may damage.
type Unit struct {
	Dir      string // unit directory
	Repo     string
	Orig     string // absolute path of the original file
	Manifest *manifest.Manifest
}

// Plant damages a unit in one way. Expect lists the gate checks that must fail.
type Plant struct {
	Name   string
	Expect []string
	// Opts adjusts the gate options for this plant.
	Opts  func(*gate.Options)
	Apply func(u *Unit) error
}

func (u *Unit) path(name string) string { return filepath.Join(u.Dir, name) }

func (u *Unit) read(name string) (string, error) {
	data, err := os.ReadFile(u.path(name))
	return string(data), err
}

// writeFile writes a new file or replaces one. Plants are a test tool and own the unit directory they get.
func (u *Unit) writeFile(name, content string) error {
	return os.WriteFile(u.path(name), []byte(content), 0o644)
}

func (u *Unit) pkg() string { return u.Manifest.Package }

// Plants returns the gate plants, one or more per check.
func Plants() []Plant {
	return []Plant{
		{Name: "stub left", Expect: []string{gate.CheckStubs}, Apply: func(u *Unit) error {
			src, err := u.read("port.go")
			if err != nil {
				return err
			}
			return u.writeFile("port.go", src+"\nvar _ = garuntime.Unported(\"planted\")\n")
		}},
		{Name: "unsafe", Expect: []string{gate.CheckUnsafe}, Apply: func(u *Unit) error {
			return u.writeFile("plant_unsafe.go", "package "+u.pkg()+"\n\nimport \"unsafe\"\n\nvar _ = unsafe.Sizeof(0)\n")
		}},
		{Name: "literal table", Expect: []string{gate.CheckLiterals}, Apply: plantLiteral},
		{Name: "panic", Expect: []string{gate.CheckPanics}, Apply: plantPanic},
		{Name: "oversized", Expect: []string{gate.CheckSize}, Apply: plantOversized},
		{Name: "missing export", Expect: []string{gate.CheckAPI}, Apply: plantMissingExport},
		// A compile error also stops vet, the tests and the worker build; behavior is then skipped.
		{Name: "does not build", Expect: []string{gate.CheckBuild, gate.CheckVet, gate.CheckTests, gate.CheckAPI}, Apply: func(u *Unit) error {
			return u.writeFile("plant_build.go", "package "+u.pkg()+"\n\nvar _ int = \"text\"\n")
		}},
		{Name: "gofmt", Expect: []string{gate.CheckGofmt}, Apply: func(u *Unit) error {
			return u.writeFile("plant_fmt.go", "package "+u.pkg()+"\n\nvar _ =   1\n")
		}},
		{Name: "vet", Expect: []string{gate.CheckVet}, Apply: func(u *Unit) error {
			// copylocks is a vet check that go test does not run, so only the vet check fails.
			return u.writeFile("plant_vet.go", "package "+u.pkg()+"\n\nimport \"sync\"\n\nfunc plantedLock(m sync.Mutex) { _ = &m }\n\nvar _ = plantedLock\n")
		}},
		{Name: "failing test", Expect: []string{gate.CheckTests}, Apply: func(u *Unit) error {
			return u.writeFile("plant_fail_test.go", "package "+u.pkg()+"\n\nimport \"testing\"\n\nfunc TestPlanted(t *testing.T) {\n\tt.Fatal(\"planted failure\")\n}\n")
		}},
		{Name: "fewer tests", Expect: []string{gate.CheckTests}, Apply: func(u *Unit) error {
			return u.writeFile("port_test.go", "package "+u.pkg()+"\n\nimport \"testing\"\n\nfunc TestOnly(t *testing.T) {}\n")
		}},
		{Name: "edited cases", Expect: []string{gate.CheckRecording}, Apply: plantEditedCases},
		{Name: "deleted recorded-from", Expect: dependsOnRecording(), Apply: func(u *Unit) error { return os.Remove(u.path(cases.RecordedFromFile)) }},
		{Name: "stale original", Expect: dependsOnRecording(), Apply: func(u *Unit) error {
			f, err := os.OpenFile(u.Orig, os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			if _, err := f.WriteString("\n"); err != nil {
				_ = f.Close()
				return err
			}
			return f.Close()
		}},
		{Name: "stale known diff", Expect: []string{gate.CheckKnown}, Opts: func(o *gate.Options) { o.AcceptKnownDiffs = true }, Apply: plantStaleKnown},
		{Name: "unreached throw", Expect: []string{gate.CheckErrors}, Apply: plantUnreachedThrow},
		{Name: "os/exec", Expect: []string{gate.CheckSpawns}, Apply: func(u *Unit) error {
			return u.writeFile("plant_exec.go", "package "+u.pkg()+"\n\nimport \"os/exec\"\n\nvar _ = exec.Command\n")
		}},
	}
}

// dependsOnRecording is the failing check when the recording is unusable. The
// checks that need the recording are reported as skipped, not failed.
func dependsOnRecording() []string { return []string{gate.CheckRecording} }

func firstCases(u *Unit, ok func(cases.Case) bool) (cases.Case, error) {
	f, err := os.Open(u.path(cases.CasesFile))
	if err != nil {
		return cases.Case{}, err
	}
	defer func() { _ = f.Close() }()
	for c, err := range cases.Read(f) {
		if err != nil {
			return cases.Case{}, err
		}
		if ok(c) {
			return c, nil
		}
	}
	return cases.Case{}, errors.New("no suitable recorded case for the plant")
}

func plantLiteral(u *Unit) error {
	orig, err := os.ReadFile(u.Orig)
	if err != nil {
		return err
	}
	c, err := firstCases(u, func(c cases.Case) bool {
		s, ok := c.Result.OK.(value.String)
		return ok && len(s) >= 4 && !strings.Contains(string(orig), string(s))
	})
	if err != nil {
		return err
	}
	return u.writeFile("plant_literal.go", "package "+u.pkg()+"\n\nvar _ = "+strconv.Quote(string(c.Result.OK.(value.String)))+"\n")
}

// plantPanic inserts a panic at the top of the first export that has error cases.
func plantPanic(u *Unit) error {
	c, err := firstCases(u, func(c cases.Case) bool { return c.Result.IsErr() })
	if err != nil {
		return err
	}
	exp, ok := u.Manifest.Export(c.Fn)
	if !ok {
		return fmt.Errorf("export %s is not in the manifest", c.Fn)
	}
	src, err := u.read("port.go")
	if err != nil {
		return err
	}
	head := "func " + exp.GoName + "("
	i := strings.Index(src, head)
	if i < 0 {
		return fmt.Errorf("port.go has no %s", head)
	}
	j := strings.Index(src[i:], "{\n")
	if j < 0 {
		return errors.New("cannot find the function body")
	}
	at := i + j + 2
	return u.writeFile("port.go", src[:at]+"\tif false {\n\t\tpanic(\"planted\")\n\t}\n"+src[at:])
}

func plantOversized(u *Unit) error {
	orig, err := os.ReadFile(u.Orig)
	if err != nil {
		return err
	}
	lines := 3*nonBlank(string(orig)) + 60
	var b strings.Builder
	b.WriteString("package " + u.pkg() + "\n\nvar _ = []int{\n")
	for i := 0; i < lines; i++ {
		b.WriteString("\t0,\n")
	}
	b.WriteString("}\n")
	return u.writeFile("plant_big.go", b.String())
}

func nonBlank(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// plantMissingExport removes the first export from the worker's __exports list.
func plantMissingExport(u *Unit) error {
	if len(u.Manifest.Exports) == 0 {
		return errors.New("the unit has no exports")
	}
	src, err := u.read("dispatch_gen.go")
	if err != nil {
		return err
	}
	key := strconv.Quote(u.Manifest.Exports[0].FullName())
	start := strings.Index(src, `case "__exports":`)
	if start < 0 {
		return errors.New("dispatch_gen.go has no __exports case")
	}
	rest := src[start:]
	switch {
	case strings.Contains(rest, key+", "):
		rest = strings.Replace(rest, key+", ", "", 1)
	case strings.Contains(rest, ", "+key):
		rest = strings.Replace(rest, ", "+key, "", 1)
	default:
		rest = strings.Replace(rest, key, "", 1)
	}
	return u.writeFile("dispatch_gen.go", src[:start]+rest)
}

func plantEditedCases(u *Unit) error {
	data, err := u.read(cases.CasesFile)
	if err != nil {
		return err
	}
	lines := strings.Split(data, "\n")
	if len(lines) < 3 || lines[0] == lines[1] {
		return errors.New("not enough different cases to edit")
	}
	lines[0], lines[1] = lines[1], lines[0]
	return u.writeFile(cases.CasesFile, strings.Join(lines, "\n"))
}

func plantStaleKnown(u *Unit) error {
	c, err := firstCases(u, func(c cases.Case) bool { return !c.Result.IsErr() })
	if err != nil {
		return err
	}
	var args []string
	for _, a := range c.Args {
		enc, merr := value.Marshal(a)
		if merr != nil {
			return merr
		}
		args = append(args, string(enc))
	}
	res, err := value.Marshal(c.Result.OK)
	if err != nil {
		return err
	}
	fn, err := value.AppendString(nil, c.Fn)
	if err != nil {
		return err
	}
	line := fmt.Sprintf(`{"fn":%s,"args":[%s],"actual":{"ok":%s},"reason":"planted: the port already matches"}`+"\n", fn, strings.Join(args, ","), res)
	if _, err := compare.ReadKnownDiffs(strings.NewReader(line)); err != nil {
		return err
	}
	return u.writeFile(diff.KnownDiffsFile, line)
}

func plantUnreachedThrow(u *Unit) error {
	cur, err := bridge.LoadManifest(u.Dir) // the recording changed the manifest since bridge
	if err != nil {
		return err
	}
	m := *cur
	m.Exports = append([]manifest.Export(nil), m.Exports...)
	if len(m.Exports) == 0 {
		return errors.New("the unit has no exports")
	}
	m.Exports[0].Throws = append(append([]manifest.Throw(nil), m.Exports[0].Throws...), manifest.Throw{Type: "PlantedError", Line: 1})
	data, err := manifest.Marshal(&m)
	if err != nil {
		return err
	}
	return u.writeFile(manifest.File, string(data))
}

// sortedCopy returns a sorted copy of names.
func sortedCopy(names []string) []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}
