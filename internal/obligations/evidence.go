package obligations

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bakhod1r/go-anything/internal/layout"
)

// appCase is the part of an app case that evidence reads.
type appCase struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Exit    int               `json:"exit"`
	Request *struct {
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"request"`
	Status int `json:"status"`
}

type evidenceSet struct {
	cases    []appCase
	effectEn []string
}

func loadEvidence(repo string) (*evidenceSet, error) {
	dir := filepath.Join(layout.GoDir(repo), "app", "cases")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return &evidenceSet{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read app cases: %w", err)
	}
	ev := &evidenceSet{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // our own recording
		if err != nil {
			return nil, fmt.Errorf("read app case %s: %w", e.Name(), err)
		}
		var c appCase
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, fmt.Errorf("parse app case %s: %w", e.Name(), err)
		}
		c.ID = strings.TrimSuffix(e.Name(), ".json")
		ev.cases = append(ev.cases, c)
	}
	var cfg struct {
		EffectEnv map[string]string `json:"effect_env"`
	}
	if data, err := os.ReadFile(filepath.Join(layout.GoDir(repo), "app", "app.json")); err == nil { //nolint:gosec // our own config
		if json.Unmarshal(data, &cfg) == nil {
			for k := range cfg.EffectEnv {
				ev.effectEn = append(ev.effectEn, k)
			}
		}
	}
	return ev, nil
}

var pathParamRE = regexp.MustCompile(`:[A-Za-z_]\w*|\{[^}]+\}|<[^>]+>|\*`)

// routeMatches reports whether a request path fits a route template.
func routeMatches(template, path string) bool {
	var b strings.Builder
	b.WriteString("^")
	last := 0
	for _, loc := range pathParamRE.FindAllStringIndex(template, -1) {
		b.WriteString(regexp.QuoteMeta(template[last:loc[0]]))
		b.WriteString("[^/]+")
		last = loc[1]
	}
	b.WriteString(regexp.QuoteMeta(template[last:]))
	b.WriteString("/?$")
	ok, err := regexp.MatchString(b.String(), path)
	return err == nil && ok
}

func (ev *evidenceSet) casesFor(f Found) []string {
	var out []string
	kind, name, _ := strings.Cut(f.ID, ":")
	_ = kind
	for _, c := range ev.cases {
		if matchCase(f, name, c, ev) {
			out = append(out, c.ID)
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

func matchCase(f Found, name string, c appCase, ev *evidenceSet) bool {
	switch f.Family {
	case FamilyFlag:
		for _, a := range c.Args {
			if a == name || strings.HasPrefix(a, name+"=") {
				return true
			}
		}
	case FamilyCommand:
		return len(c.Args) > 0 && c.Args[0] == name
	case FamilyRoute:
		method, path, _ := strings.Cut(name, " ")
		if c.Request != nil && (method == "ANY" || strings.EqualFold(c.Request.Method, method)) {
			p, _, _ := strings.Cut(c.Request.Path, "?")
			return routeMatches(path, p)
		}
	case FamilyEnv:
		if _, ok := c.Env[name]; ok {
			return true
		}
		for _, k := range ev.effectEn {
			if k == name {
				return true
			}
		}
	case FamilyFail:
		_, lit, _ := strings.Cut(name[strings.LastIndex(name, ":")+1:], " ")
		if n, err := strconv.Atoi(lit); err == nil {
			return c.Kind == "cli" && c.Exit == n
		}
		return (c.Kind == "cli" && c.Exit != 0) || c.Status >= 500
	}
	return false
}
