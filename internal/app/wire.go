package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/layout"
)

// ErrNotGated reports a wire of a unit that has not passed the gate for its current port and cases.
var ErrNotGated = errors.New("the unit has not passed the gate")

// CLIRoute runs a unit function for command lines that match Argv.
type CLIRoute struct {
	ID     string   `json:"id"`
	Unit   string   `json:"unit"`
	Fn     string   `json:"fn"`
	Argv   []string `json:"argv"` // literals, and "{}" for an argument passed to the function
	Types  []string `json:"types"`
	Stdout string   `json:"stdout"` // {result} stands for the function's result
}

// HTTPRoute answers requests that match Method and Path from a unit function.
type HTTPRoute struct {
	ID          string   `json:"id"`
	Unit        string   `json:"unit"`
	Fn          string   `json:"fn"`
	Method      string   `json:"method"`
	Path        []string `json:"path"` // segments: literals, and "{}" for an argument
	Types       []string `json:"types"`
	BodyFields  []string `json:"body_fields,omitempty"`
	JSONKey     string   `json:"json_key,omitempty"`
	Text        bool     `json:"text,omitempty"`
	ContentType string   `json:"content_type,omitempty"`
	Status      int      `json:"status,omitempty"`
}

// WireFile is go/app/wire.json.
type WireFile struct {
	Format string      `json:"format"`
	CLI    []CLIRoute  `json:"cli"`
	HTTP   []HTTPRoute `json:"http"`
}

// ReadWire loads wire.json; a missing file is an empty table.
func ReadWire(repo string) (*WireFile, error) {
	data, err := os.ReadFile(WirePath(repo))
	if errors.Is(err, fs.ErrNotExist) {
		return &WireFile{Format: WireFormat, CLI: []CLIRoute{}, HTTP: []HTTPRoute{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read wire.json: %w", err)
	}
	var w WireFile
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, fmt.Errorf("parse wire.json: %w", err)
	}
	if w.Format != WireFormat {
		return nil, fmt.Errorf("wire.json has format %q, want %q", w.Format, WireFormat)
	}
	if w.CLI == nil {
		w.CLI = []CLIRoute{}
	}
	if w.HTTP == nil {
		w.HTTP = []HTTPRoute{}
	}
	return &w, nil
}

// WireOptions configure Wire.
type WireOptions struct {
	Repo        string
	ID          string
	Unit        string // the unit directory name under go/
	Fn          string // the export, as named in the original
	CLI         string // command-line template, such as "slug {}": one "{}", "{int}", "{float}" or "{bool}" per argument
	HTTP        string // "METHOD /path/{}", with {}, {int}, {float} or {bool} segments
	Stdout      string // CLI output template; default "{result}\n"
	BodyFields  []string
	JSONKey     string
	Text        bool
	ContentType string
	Status      int
	Audit       *audit.Log
}

// WireResult says what Wire did.
type WireResult struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Unit   string `json:"unit"`
	Fn     string `json:"fn"`
	Routes int    `json:"routes"`
}

// splitTemplate splits a template into tokens and the types of its placeholders.
func splitTemplate(parts []string) (tokens, types []string, err error) {
	for _, p := range parts {
		switch p {
		case "{}", "{string}":
			tokens, types = append(tokens, "{}"), append(types, "string")
		case "{int}", "{float}", "{bool}":
			tokens, types = append(tokens, "{}"), append(types, strings.Trim(p, "{}"))
		default:
			if strings.ContainsAny(p, "{}") {
				return nil, nil, fmt.Errorf("bad placeholder %q: use {}, {int}, {float} or {bool}", p)
			}
			tokens = append(tokens, p)
		}
	}
	return tokens, types, nil
}

// unitGated reports nil when the last gate event for the unit passed for the current port and cases.
func unitGated(repo, unitDir, name string) error {
	data, err := os.ReadFile(filepath.Join(unitDir, cases.RecordedFromFile)) //nolint:gosec // our own recording
	if err != nil {
		return fmt.Errorf("%w: the recording is missing", ErrNotGated)
	}
	rf, err := cases.ParseRecordedFrom(data)
	if err != nil {
		return err
	}
	portSHA, err := diff.PortSHA(unitDir)
	if err != nil {
		return err
	}
	var last *audit.Event
	for e, rerr := range audit.Read(layout.AuditFile(repo)) {
		if rerr != nil {
			return rerr
		}
		if e.Cmd == "gate" && e.Unit == name {
			ev := e
			last = &ev
		}
	}
	switch {
	case last == nil:
		return fmt.Errorf("%w: no gate run is on record (run `go-anything gate go/%s`)", ErrNotGated, name)
	case !last.Pass:
		return fmt.Errorf("%w: the last gate failed", ErrNotGated)
	case last.PortSHA != portSHA:
		return fmt.Errorf("%w: the port changed since the last passing gate", ErrNotGated)
	case last.CasesHash != rf.CasesHash:
		return fmt.Errorf("%w: the recording changed since the last passing gate", ErrNotGated)
	}
	return nil
}

// Wire adds (or replaces) one route that runs a gated unit function in Go, regenerates the
// front-door and builds it. It refuses a unit that has not passed the gate.
func Wire(ctx context.Context, o WireOptions) (*WireResult, error) {
	cfg, err := ReadConfig(o.Repo)
	if err != nil {
		return nil, err
	}
	if (o.CLI == "") == (o.HTTP == "") {
		return nil, errors.New("wire needs exactly one of --cli and --http")
	}
	if (o.CLI != "") != (cfg.Kind == KindCLI) {
		return nil, fmt.Errorf("the recorded app is %s: wire it with --%s", cfg.Kind, cfg.Kind)
	}
	unitDir := layout.UnitDir(o.Repo, o.Unit)
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, fmt.Errorf("wire %s: %w", o.Unit, err)
	}
	params := -1
	for _, e := range m.Exports {
		if e.Name == o.Fn {
			params = len(e.Params)
		}
	}
	if params < 0 {
		return nil, fmt.Errorf("unit %s has no export %q", o.Unit, o.Fn)
	}
	if err = unitGated(o.Repo, unitDir, o.Unit); err != nil {
		return nil, fmt.Errorf("wire %s: %w", o.Unit, err)
	}
	wf, err := ReadWire(o.Repo)
	if err != nil {
		return nil, err
	}
	id := o.ID
	if id == "" {
		id = o.Unit + "." + o.Fn
	}
	n := 0
	if o.CLI != "" {
		tokens, types, terr := splitTemplate(strings.Fields(o.CLI))
		if terr != nil {
			return nil, terr
		}
		if len(types) != params {
			return nil, fmt.Errorf("%s takes %d arguments but the template has %d placeholders", o.Fn, params, len(types))
		}
		stdout := o.Stdout
		if stdout == "" {
			stdout = "{result}\n"
		}
		stdout = strings.NewReplacer(`\n`, "\n", `\t`, "\t").Replace(stdout)
		route := CLIRoute{ID: id, Unit: o.Unit, Fn: o.Fn, Argv: tokens, Types: types, Stdout: stdout}
		wf.CLI = replaceCLI(wf.CLI, route)
		n = len(wf.CLI)
	} else {
		method, path, ok := strings.Cut(o.HTTP, " ")
		if !ok || !strings.HasPrefix(strings.TrimSpace(path), "/") {
			return nil, errors.New(`--http wants "METHOD /path", for example "GET /slug/{}"`)
		}
		tokens, types, terr := splitTemplate(strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/"))
		if terr != nil {
			return nil, terr
		}
		if len(types)+len(o.BodyFields) != params {
			return nil, fmt.Errorf("%s takes %d arguments but the route supplies %d (path placeholders plus --body fields)", o.Fn, params, len(types)+len(o.BodyFields))
		}
		route := HTTPRoute{ID: id, Unit: o.Unit, Fn: o.Fn, Method: strings.ToUpper(method), Path: tokens, Types: types,
			BodyFields: o.BodyFields, JSONKey: o.JSONKey, Text: o.Text, ContentType: o.ContentType, Status: o.Status}
		wf.HTTP = replaceHTTP(wf.HTTP, route)
		n = len(wf.HTTP)
	}
	wf.Format = WireFormat
	// Build first: a table that does not compile must not replace the one that does.
	if _, err = buildWith(ctx, o.Repo, wf, false); err != nil {
		return nil, err
	}
	if err = writeJSONFile(WirePath(o.Repo), wf); err != nil {
		return nil, err
	}
	if o.Audit != nil {
		if err := o.Audit.Append(audit.Event{Cmd: "app wire", Unit: o.Unit, Pass: true, Detail: "wired " + id + " to " + o.Fn}); err != nil {
			return nil, err
		}
	}
	return &WireResult{ID: id, Kind: cfg.Kind, Unit: o.Unit, Fn: o.Fn, Routes: n}, nil
}

func replaceCLI(list []CLIRoute, r CLIRoute) []CLIRoute {
	for i := range list {
		if list[i].ID == r.ID {
			list[i] = r
			return list
		}
	}
	return append(list, r)
}

func replaceHTTP(list []HTTPRoute, r HTTPRoute) []HTTPRoute {
	for i := range list {
		if list[i].ID == r.ID {
			list[i] = r
			return list
		}
	}
	return append(list, r)
}
