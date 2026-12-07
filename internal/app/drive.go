package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/process"
)

// Target is what a set of cases is run against: the original or a front-door.
type Target struct {
	Cmd  []string // the program and its leading arguments (cli), or the server start command (http)
	Env  []string // KEY=VALUE entries added to the environment
	Path string   // PATH for the program; empty inherits
}

// Runner runs cases against a target in fresh copies of the fixture.
type Runner struct {
	Repo    string
	Cfg     *Config
	Environ []string // the parent environment, for PATH
}

const (
	cliTimeout   = 30 * time.Second
	httpTimeout  = 15 * time.Second
	readyTimeout = 20 * time.Second
	stopGrace    = 2 * time.Second
)

func (r *Runner) fixtureDir() string {
	if r.Cfg.Fixture == "" {
		return r.Repo
	}
	return filepath.Join(r.Repo, filepath.FromSlash(r.Cfg.Fixture))
}

// workCopy makes a fresh copy of the fixture and returns its path and a function that removes it.
func (r *Runner) workCopy() (string, func(), error) {
	tmp, err := os.MkdirTemp("", "go-anything-app-")
	if err != nil {
		return "", nil, fmt.Errorf("work dir: %w", err)
	}
	resolved := tmp
	if p, perr := filepath.EvalSymlinks(tmp); perr == nil {
		resolved = p
	}
	work := filepath.Join(resolved, "work")
	cleanup := func() { _ = os.RemoveAll(tmp) }
	if err := copyTree(r.fixtureDir(), work); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("copy fixture: %w", err)
	}
	return work, cleanup, nil
}

func (r *Runner) baseEnv(work string, t Target) []string {
	path := t.Path
	if path == "" {
		for _, e := range r.Environ {
			if v, ok := strings.CutPrefix(e, "PATH="); ok {
				path = v
			}
		}
	}
	return []string{"PATH=" + path, "HOME=" + work, "LANG=C.UTF-8", "TZ=UTC", "PYTHONDONTWRITEBYTECODE=1"}
}

// normalizer replaces the work directory in text with $WORK.
func normalizer(work string) func(string) string {
	olds := []string{work}
	if p, err := filepath.EvalSymlinks(work); err == nil && p != work {
		olds = append(olds, p)
	}
	return func(s string) string {
		for _, o := range olds {
			s = strings.ReplaceAll(s, o, "$WORK")
		}
		return s
	}
}

func sortedEnv(m map[string]string) []string {
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

// Run runs the inputs held by in against t and returns what happened, one Case per input.
func (r *Runner) Run(ctx context.Context, in []Case, t Target) ([]Case, error) {
	if len(t.Cmd) == 0 {
		return nil, errors.New("no command to run")
	}
	sk, err := startSinks(r.Cfg.Effects)
	if err != nil {
		return nil, err
	}
	defer sk.close()
	if r.Cfg.Kind == KindHTTP {
		return r.runHTTP(ctx, in, t, sk)
	}
	out := make([]Case, 0, len(in))
	for i, c := range in {
		got, err := r.runCLI(ctx, c, t, sk)
		if err != nil {
			return nil, fmt.Errorf("case %s: %w", caseID(i), err)
		}
		out = append(out, got)
	}
	return out, nil
}

func (r *Runner) runCLI(ctx context.Context, c Case, t Target, sk *sinks) (Case, error) {
	work, cleanup, err := r.workCopy()
	if err != nil {
		return Case{}, err
	}
	defer cleanup()
	before, err := snapshot(work)
	if err != nil {
		return Case{}, err
	}
	env := append(r.baseEnv(work, t), sortedEnv(c.Env)...)
	env = append(env, sk.env(r.Cfg.EffectEnv)...)
	env = append(env, t.Env...)
	res, err := process.Run(ctx, process.Spec{
		Name: t.Cmd[0], Args: append(append([]string{}, t.Cmd[1:]...), c.Args...), Dir: work, Env: env,
		Stdin: strings.NewReader(c.Stdin), Timeout: cliTimeout,
	})
	var ee *process.ExitError
	if err != nil && !errors.As(err, &ee) {
		return Case{}, err
	}
	norm := normalizer(work)
	after, err := snapshot(work)
	if err != nil {
		return Case{}, err
	}
	files, removed, err := fileChanges(work, before, after, norm)
	if err != nil {
		return Case{}, err
	}
	got := Case{
		Format: CaseFormat, Kind: KindCLI, Args: c.Args, Stdin: c.Stdin, Env: c.Env, Exit: res.ExitCode,
		Stdout: norm(string(res.Stdout)), Stderr: norm(string(res.Stderr)), Files: files, Removed: removed,
		Effects: sk.take(),
	}
	if len(got.Files) == 0 {
		got.Files = nil
	}
	if db, err := r.dump(ctx, work, t); err != nil {
		return Case{}, err
	} else if db != "" {
		got.DB = norm(db)
	}
	return got, nil
}

// dump runs the db-dump command in the work copy.
func (r *Runner) dump(ctx context.Context, work string, t Target) (string, error) {
	if len(r.Cfg.DBDump) == 0 {
		return "", nil
	}
	res, err := process.Run(ctx, process.Spec{Name: r.Cfg.DBDump[0], Args: r.Cfg.DBDump[1:], Dir: work, Env: r.baseEnv(work, Target{Path: t.Path}), Timeout: cliTimeout})
	if err != nil {
		return "", fmt.Errorf("db dump: %w", err)
	}
	return string(res.Stdout), nil
}

type server struct {
	proc *process.Proc
	port int
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("free port: %w", err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port, nil //nolint:forcetypeassert // a TCP listener
}

func (r *Runner) startServer(ctx context.Context, work string, t Target, sk *sinks) (*server, error) {
	port := r.Cfg.Port
	if port == 0 {
		var err error
		if port, err = freePort(); err != nil {
			return nil, err
		}
	}
	env := append(r.baseEnv(work, t), "PORT="+strconv.Itoa(port))
	env = append(env, sk.env(r.Cfg.EffectEnv)...)
	env = append(env, t.Env...)
	p, err := process.Start(ctx, process.Spec{Name: t.Cmd[0], Args: t.Cmd[1:], Dir: work, Env: env})
	if err != nil {
		return nil, err
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stdout) }()
	deadline := time.Now().Add(readyTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-p.Done():
			return nil, fmt.Errorf("the server exited before it listened: %s", p.Stderr())
		default:
		}
		if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond); err == nil {
			_ = c.Close()
			return &server{proc: p, port: port}, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = p.Close(stopGrace)
	return nil, fmt.Errorf("the server did not listen on port %d within %s: %s", port, readyTimeout, p.Stderr())
}

func (s *server) stop() { _ = s.proc.Close(stopGrace) }

func (r *Runner) runHTTP(ctx context.Context, in []Case, t Target, sk *sinks) ([]Case, error) {
	var (
		srv     *server
		work    string
		cleanup func()
		out     []Case
	)
	stop := func() {
		if srv != nil {
			srv.stop()
			srv = nil
		}
		if cleanup != nil {
			cleanup()
			cleanup = nil
		}
	}
	defer stop()
	pace := time.Duration(r.Cfg.PaceMS) * time.Millisecond
	if pace == 0 && len(r.Cfg.Effects) > 0 {
		pace = 100 * time.Millisecond
	}
	for i, c := range in {
		if srv == nil || r.Cfg.Fresh {
			stop()
			var err error
			if work, cleanup, err = r.workCopy(); err != nil {
				return nil, err
			}
			if srv, err = r.startServer(ctx, work, t, sk); err != nil {
				return nil, fmt.Errorf("case %s: %w", caseID(i), err)
			}
			sk.take()
		}
		got, err := doRequest(ctx, srv.port, c, normalizer(work))
		if err != nil {
			return nil, fmt.Errorf("case %s: %w", caseID(i), err)
		}
		time.Sleep(pace)
		got.Effects = sk.take()
		if db, derr := r.dump(ctx, work, t); derr != nil {
			return nil, derr
		} else if db != "" {
			got.DB = normalizer(work)(db)
		}
		out = append(out, got)
	}
	return out, nil
}

func doRequest(ctx context.Context, port int, c Case, norm func(string) string) (Case, error) {
	if c.Request == nil {
		return Case{}, errors.New("an http case needs a request")
	}
	rq := c.Request
	var body io.Reader
	ctype := ""
	switch b := rq.Body.(type) {
	case nil:
	case string:
		body, ctype = strings.NewReader(b), "text/plain"
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return Case{}, fmt.Errorf("encode request body: %w", err)
		}
		body, ctype = bytes.NewReader(data), "application/json"
	}
	method := strings.ToUpper(rq.Method)
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:"+strconv.Itoa(port)+rq.Path, body)
	if err != nil {
		return Case{}, fmt.Errorf("request %s %s: %w", method, rq.Path, err)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range rq.Headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: httpTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return Case{}, fmt.Errorf("request %s %s: %w", method, rq.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Case{}, fmt.Errorf("read response of %s %s: %w", method, rq.Path, err)
	}
	got := Case{Format: CaseFormat, Kind: KindHTTP, Request: rq, Status: resp.StatusCode, Headers: map[string]string{}}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		got.Headers["content-type"] = ct
	}
	if loc := resp.Header.Get("Location"); loc != "" {
		got.Headers["location"] = loc
	}
	if len(data) > 0 {
		var v any
		if strings.Contains(resp.Header.Get("Content-Type"), "json") && json.Unmarshal(data, &v) == nil {
			got.Body = v
		} else {
			got.Body = norm(string(data))
		}
	}
	return got, nil
}
