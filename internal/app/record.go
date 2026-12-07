package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/process"
)

// RecordOptions configure Record.
type RecordOptions struct {
	Repo         string
	Kind         string   // cli or http
	Cmd          []string // cli: the command; the cases supply the arguments
	Start        string   // http: the server start command
	Fixture      string
	CasesFile    string // cli: one case per line
	RequestsFile string // http: one JSON request per line
	Port         int
	Fresh        bool
	PaceMS       int
	Effects      []string
	EffectEnv    []string // NAME=http-url or NAME=smtp-host
	DBDump       string
	Environ      []string
	Audit        *audit.Log
}

// RecordResult says what Record wrote.
type RecordResult struct {
	Kind  string `json:"kind"`
	Cases int    `json:"cases"`
	Dir   string `json:"dir"`
}

// parseCaseLine reads one line of a cases file: a JSON object with args, stdin and env, or the
// arguments as a command line.
func parseCaseLine(line string) (Case, error) {
	c := Case{Format: CaseFormat, Kind: KindCLI}
	if strings.HasPrefix(line, "{") {
		var in struct {
			Args  []string          `json:"args"`
			Stdin string            `json:"stdin"`
			Env   map[string]string `json:"env"`
		}
		if err := json.Unmarshal([]byte(line), &in); err != nil {
			return c, fmt.Errorf("bad case %q: %w", line, err)
		}
		c.Args, c.Stdin, c.Env = in.Args, in.Stdin, in.Env
		return c, nil
	}
	args, err := process.SplitCommand(line)
	if err != nil {
		return c, fmt.Errorf("bad case %q: %w", line, err)
	}
	c.Args = args
	return c, nil
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // a file the user named
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out, sc.Err()
}

func readInputs(o RecordOptions) ([]Case, error) {
	var out []Case
	if o.Kind == KindHTTP {
		lines, err := readLines(o.RequestsFile)
		if err != nil {
			return nil, fmt.Errorf("requests: %w", err)
		}
		for _, l := range lines {
			var rq Request
			if err := json.Unmarshal([]byte(l), &rq); err != nil {
				return nil, fmt.Errorf("bad request %q: %w", l, err)
			}
			out = append(out, Case{Format: CaseFormat, Kind: KindHTTP, Request: &rq})
		}
		return out, nil
	}
	lines, err := readLines(o.CasesFile)
	if err != nil {
		return nil, fmt.Errorf("cases: %w", err)
	}
	for _, l := range lines {
		c, err := parseCaseLine(l)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func effectEnvMap(list []string) (map[string]string, error) {
	if len(list) == 0 {
		return nil, nil
	}
	m := map[string]string{}
	for _, e := range list {
		name, kind, ok := strings.Cut(e, "=")
		if !ok || name == "" || (kind != "http-url" && kind != "smtp-host") {
			return nil, fmt.Errorf("bad --effect-env %q: want NAME=http-url or NAME=smtp-host", e)
		}
		m[name] = kind
	}
	return m, nil
}

// Record runs the original over the inputs twice, refuses a case that differs between the two
// runs, and writes go/app/app.json and one go/app/cases/<id>.json per case.
func Record(ctx context.Context, o RecordOptions) (*RecordResult, error) {
	if o.Kind != KindCLI && o.Kind != KindHTTP {
		return nil, errors.New("record needs --cli or --http")
	}
	cfg := &Config{Format: ConfigFormat, Kind: o.Kind, Fixture: o.Fixture, Port: o.Port, Fresh: o.Fresh, PaceMS: o.PaceMS, Effects: o.Effects}
	var err error
	if o.Kind == KindHTTP {
		if o.Start == "" || o.RequestsFile == "" {
			return nil, errors.New("--http needs --start and --requests")
		}
		if cfg.Cmd, err = process.SplitCommand(o.Start); err != nil {
			return nil, fmt.Errorf("--start: %w", err)
		}
	} else {
		if len(o.Cmd) == 0 || o.CasesFile == "" {
			return nil, errors.New("--cli needs --cases and the command after --")
		}
		cfg.Cmd = o.Cmd
	}
	if cfg.EffectEnv, err = effectEnvMap(o.EffectEnv); err != nil {
		return nil, err
	}
	if o.DBDump != "" {
		if cfg.DBDump, err = process.SplitCommand(o.DBDump); err != nil {
			return nil, fmt.Errorf("--db-dump: %w", err)
		}
	}
	inputs, err := readInputs(o)
	if err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, ErrNoCases
	}
	r := &Runner{Repo: o.Repo, Cfg: cfg, Environ: o.Environ}
	first, err := r.Run(ctx, inputs, Target{Cmd: cfg.Cmd})
	if err != nil {
		return nil, err
	}
	second, err := r.Run(ctx, inputs, Target{Cmd: cfg.Cmd})
	if err != nil {
		return nil, err
	}
	for i := range first {
		if d := Differences(first[i], second[i]); len(d) > 0 {
			return nil, fmt.Errorf("case %s is not deterministic (%s): pin what varies, or leave the case out", caseID(i), d[0])
		}
	}
	if err := writeJSONFile(ConfigPath(o.Repo), cfg); err != nil {
		return nil, err
	}
	if err := writeCases(o.Repo, first); err != nil {
		return nil, err
	}
	if o.Audit != nil {
		if err := o.Audit.Append(audit.Event{Cmd: "app record", Unit: "app", Pass: true, Detail: fmt.Sprintf("%d %s cases", len(first), o.Kind)}); err != nil {
			return nil, err
		}
	}
	return &RecordResult{Kind: o.Kind, Cases: len(first), Dir: CasesDir(o.Repo)}, nil
}
