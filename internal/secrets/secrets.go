package secrets

import (
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

// ErrSecretFound is matched by the LeakError that Check returns.
var ErrSecretFound = errors.New("a secret would be recorded")

// minSecretLen is the shortest environment value treated as a secret.
const minSecretLen = 8

// Redacted replaces a secret in Redact output.
const Redacted = "[redacted]"

var envNamePattern = regexp.MustCompile(`(?i)token|passw|secret|credential|api[_-]?key|private[_-]?key|auth|session|cookie|^database_url$`)

// patterns are credentials recognised by shape. Names are safe to print.
var patterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"JWT", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{5,}\.eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`)},
	{"PEM block", regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?(?:-----END [A-Z0-9 ]+-----|\z)`)},
	{"AWS access key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"GitHub token", regexp.MustCompile(`\bghp_[A-Za-z0-9]{20,}`)},
	{"API secret key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`)},
	{"Slack token", regexp.MustCompile(`\bxox[abp]-[A-Za-z0-9-]{10,}`)},
	{"Bearer token", regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{8,}`)},
	{"URL credentials", regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)},
}

// Finding is one secret in one place. It never holds the secret's value.
type Finding struct {
	Case string // case id, empty when scanning loose text
	Name string // environment variable name, or the pattern name
	Env  bool   // true when Name is an environment variable
}

func (f Finding) String() string {
	what := "text shaped like a " + f.Name
	if f.Env {
		what = "the value of $" + f.Name
	}
	if f.Case == "" {
		return what
	}
	return "case " + f.Case + " contains " + what
}

// LeakError reports what Check found.
type LeakError struct{ Findings []Finding }

func (e *LeakError) Error() string {
	parts := make([]string, len(e.Findings))
	for i, f := range e.Findings {
		parts[i] = f.String()
	}
	return "refusing to record: " + strings.Join(parts, "; ") + " (remove the secret from the inputs or the environment)"
}

// Is makes errors.Is(err, ErrSecretFound) true.
func (e *LeakError) Is(target error) bool { return target == ErrSecretFound }

// Scanner looks for secrets taken from an environment and from known shapes.
type Scanner struct {
	vars []envVar
}

type envVar struct{ name, value string }

// NewScanner builds a Scanner from KEY=VALUE entries such as os.Environ().
// Only variables whose name looks secret and whose value has at least 8
// characters count.
func NewScanner(environ []string) *Scanner {
	s := &Scanner{}
	for _, kv := range environ {
		name, val, ok := strings.Cut(kv, "=")
		if ok && len(val) >= minSecretLen && envNamePattern.MatchString(name) {
			s.vars = append(s.vars, envVar{name, val})
		}
	}
	sort.Slice(s.vars, func(i, j int) bool {
		if s.vars[i].name != s.vars[j].name {
			return s.vars[i].name < s.vars[j].name
		}
		return s.vars[i].value < s.vars[j].value
	})
	return s
}

// ScanText returns the secrets found in text, sorted and without duplicates.
func (s *Scanner) ScanText(text string) []Finding {
	var out []Finding
	for _, v := range s.vars {
		if strings.Contains(text, v.value) {
			out = append(out, Finding{Name: v.name, Env: true})
		}
	}
	for _, p := range patterns {
		if p.re.MatchString(text) {
			out = append(out, Finding{Name: p.name})
		}
	}
	return out
}

// ScanCase returns the secrets in every string of a case: arguments, result,
// error, arguments after the call and stdout.
func (s *Scanner) ScanCase(c cases.Case) []Finding {
	seen := map[Finding]bool{}
	var out []Finding
	add := func(text string) {
		for _, f := range s.ScanText(text) {
			f.Case = c.ID
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	add(c.Stdout)
	for _, v := range c.Args {
		walk(v, add)
	}
	for _, v := range c.ArgsAfter {
		walk(v, add)
	}
	if c.Result.IsErr() {
		add(c.Result.Err.Type)
		add(c.Result.Err.Message)
	} else {
		walk(c.Result.OK, add)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Env != out[j].Env {
			return out[i].Env
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Check scans cases and returns a *LeakError naming every finding, or nil.
func (s *Scanner) Check(cs []cases.Case) error {
	var all []Finding
	for _, c := range cs {
		all = append(all, s.ScanCase(c)...)
	}
	if len(all) == 0 {
		return nil
	}
	return &LeakError{Findings: all}
}

// Redact replaces every secret in text with Redacted. Use it on logs and on
// error text before they are shown.
func (s *Scanner) Redact(text string) string {
	vars := append([]envVar(nil), s.vars...)
	sort.SliceStable(vars, func(i, j int) bool { return len(vars[i].value) > len(vars[j].value) })
	for _, v := range vars {
		text = strings.ReplaceAll(text, v.value, Redacted)
	}
	for _, p := range patterns {
		text = p.re.ReplaceAllString(text, Redacted)
	}
	return text
}

// walk calls fn on every string inside v, including object keys, class names,
// map keys and bytes read as text.
func walk(v value.V, fn func(string)) {
	switch x := v.(type) {
	case value.String:
		fn(string(x))
	case value.Bytes:
		fn(string(x))
	case value.List:
		for _, e := range x {
			walk(e, fn)
		}
	case value.Tuple:
		for _, e := range x {
			walk(e, fn)
		}
	case value.Set:
		for _, e := range x.Items {
			walk(e, fn)
		}
	case value.Object:
		for _, e := range x.Entries {
			fn(e.Key)
			walk(e.Value, fn)
		}
	case value.Map:
		for _, p := range x.Pairs {
			walk(p.Key, fn)
			walk(p.Value, fn)
		}
	case value.Instance:
		fn(x.Class)
		walk(x.Fields, fn)
	}
}
