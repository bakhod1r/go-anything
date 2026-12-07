package secrets

import (
	"errors"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

const (
	apiValue  = "sk-live-9f8e7d6c5b4a"
	passValue = "hunter2hunter2"
)

func scanner() *Scanner {
	return NewScanner([]string{
		"PATH=/usr/bin:/bin",
		"GITHUB_TOKEN=" + apiValue,
		"DB_PASSWORD=" + passValue,
		"MY_API_KEY=short",       // too short to count
		"HOME=/home/someone/dir", // name is not secret-looking
		"BROKEN_ENTRY",
		"STRIPE_API-KEY=" + "abcdefgh12345678",
	})
}

func caseWith(id string, args ...value.V) cases.Case {
	return cases.Case{ID: id, Fn: "f", Args: args, Result: cases.Result{OK: value.Null{}}, Source: cases.SourceGenerated}
}

func TestNewScannerFiltersEnvironment(t *testing.T) {
	t.Parallel()
	if n := len(scanner().vars); n != 3 {
		t.Fatalf("kept %d variables, want 3 (token, password, api-key)", n)
	}
}

func TestScanCase(t *testing.T) {
	t.Parallel()
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc123"
	tests := []struct {
		name string
		c    cases.Case
		want []string
	}{
		{"clean", caseWith("c1", value.String("hello world"), value.Int(5)), nil},
		{"env value in arg", caseWith("c2", value.String("use "+apiValue+" now")), []string{"GITHUB_TOKEN"}},
		{"env value in nested object key", caseWith("c3", value.Object{Entries: []value.Entry{{Key: passValue, Value: value.Null{}}}}), []string{"DB_PASSWORD"}},
		{"env value in list in map", caseWith("c4", value.Map{Pairs: []value.Pair{{Key: value.Int(1), Value: value.List{value.String(apiValue)}}}}), []string{"GITHUB_TOKEN"}},
		{"env value in bytes", caseWith("c5", value.Bytes(passValue)), []string{"DB_PASSWORD"}},
		{"env value in tuple, set, instance", caseWith("c6", value.Tuple{value.String(apiValue)}, value.Set{Items: []value.V{value.String(passValue)}}, value.Instance{Class: "C", Fields: value.Object{Entries: []value.Entry{{Key: "k", Value: value.String(apiValue)}}}}), []string{"DB_PASSWORD", "GITHUB_TOKEN"}},
		{"jwt", caseWith("c7", value.String(jwt)), []string{"JWT"}},
		{"pem", caseWith("c8", value.String("-----BEGIN RSA PRIVATE KEY-----\nabc")), []string{"PEM block"}},
		{"bearer", caseWith("c9", value.String("Authorization: Bearer abcdefgh12345")), []string{"Bearer token"}},
		{"short bearer is not a token", caseWith("c10", value.String("Bearer abc")), nil},
		{"url credentials", caseWith("c11", value.String("postgres://user:pa55@host/db")), []string{"URL credentials"}},
		{"url without credentials", caseWith("c12", value.String("https://example.com/a@b")), nil},
	}
	for _, tc := range tests {
		fs := scanner().ScanCase(tc.c)
		var got []string
		for _, f := range fs {
			got = append(got, f.Name)
			if f.Case != tc.c.ID {
				t.Errorf("%s: finding names case %q", tc.name, f.Case)
			}
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: findings %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestScanCaseCoversResultsStdoutAndArgsAfter(t *testing.T) {
	t.Parallel()
	base := func() cases.Case { return caseWith("x") }
	withResult := base()
	withResult.Result = cases.Result{OK: value.String(apiValue)}
	withErr := base()
	withErr.Result = cases.Result{Err: &cases.Error{Type: "E", Message: "bad token " + apiValue}}
	withStdout := base()
	withStdout.Stdout = "debug: " + passValue
	withAfter := base()
	withAfter.ArgsAfter = []value.V{value.String(passValue)}
	for name, c := range map[string]cases.Case{"result": withResult, "error": withErr, "stdout": withStdout, "args_after": withAfter} {
		if len(scanner().ScanCase(c)) != 1 {
			t.Errorf("%s: want exactly one finding", name)
		}
	}
}

func TestCheckNeverLeaksValues(t *testing.T) {
	t.Parallel()
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc123"
	cs := []cases.Case{
		caseWith("ok-1", value.String("fine")),
		caseWith("bad-2", value.String(apiValue), value.String("x://u:topsecretpw@h")),
		caseWith("bad-3", value.String(jwt)),
	}
	err := scanner().Check(cs)
	if !errors.Is(err, ErrSecretFound) {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	for _, leaked := range []string{apiValue, passValue, jwt, "topsecretpw"} {
		if strings.Contains(msg, leaked) {
			t.Errorf("error text leaks %q: %s", leaked, msg)
		}
	}
	for _, want := range []string{"bad-2", "GITHUB_TOKEN", "bad-3", "JWT", "URL credentials"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error text lacks %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "ok-1") {
		t.Error("clean case named in error")
	}
	var le *LeakError
	if !errors.As(err, &le) || len(le.Findings) != 3 {
		t.Fatalf("findings: %+v", le)
	}
	if scanner().Check(cs[:1]) != nil {
		t.Error("clean cases must pass")
	}
}

func TestRedact(t *testing.T) {
	t.Parallel()
	in := "curl -H 'Authorization: Bearer abcdefgh12345' https://u:pw123@h/x?k=" + apiValue + " and " + passValue
	out := scanner().Redact(in)
	for _, leaked := range []string{apiValue, passValue, "abcdefgh12345", "u:pw123@"} {
		if strings.Contains(out, leaked) {
			t.Errorf("Redact leaves %q in %q", leaked, out)
		}
	}
	if !strings.Contains(out, Redacted) {
		t.Errorf("no marker in %q", out)
	}
	if got := scanner().Redact("nothing here"); got != "nothing here" {
		t.Errorf("clean text changed: %q", got)
	}
}

func TestFindingString(t *testing.T) {
	t.Parallel()
	if got := (Finding{Case: "c1", Name: "TOKEN", Env: true}).String(); got != "case c1 contains the value of $TOKEN" {
		t.Errorf("got %q", got)
	}
	if got := (Finding{Name: "JWT"}).String(); got != "text shaped like a JWT" {
		t.Errorf("got %q", got)
	}
}

func TestRedactShapesAndPEM(t *testing.T) {
	t.Parallel()
	pem := "-----BEGIN RSA PRIVATE KEY-----\nMIIBOgIBAAJBAKj34GkxFhD90vcNLYLInFEX6Ppy1tPf\n-----END RSA PRIVATE KEY-----"
	tests := []struct {
		name, in, want string
	}{
		{"pem with end", "a\n" + pem + "\nafter", "a\n" + Redacted + "\nafter"},
		{"pem without end", "a\n-----BEGIN PRIVATE KEY-----\nMIIBOgIBAAJB\nmore", "a\n" + Redacted},
		{"aws", "id AKIAIOSFODNN7EXAMPLE end", "id " + Redacted + " end"},
		{"github", "t ghp_abcdefghijklmnopqrstuvwxyz0123456789 e", "t " + Redacted + " e"},
		{"sk", "k sk-abcdefghijklmnopqrstuvwx e", "k " + Redacted + " e"},
		{"slack", "s xoxb-1234567890-abcdefghij e", "s " + Redacted + " e"},
		{"plain", "nothing here", "nothing here"},
	}
	s := NewScanner(nil)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := s.Redact(tc.in); got != tc.want {
				t.Errorf("Redact = %q, want %q", got, tc.want)
			}
			if tc.want != tc.in && len(s.ScanText(tc.in)) == 0 {
				t.Error("ScanText found nothing")
			}
		})
	}
}

func TestEnvNamesAndLongestFirst(t *testing.T) {
	t.Parallel()
	s := NewScanner([]string{
		"AUTH_HEADER=authvalue1", "SESSION_ID=sessvalue1", "MY_COOKIE=cookievalue", "DATABASE_URL=postgres-host-1",
		"HARMLESS=plainvalue1",
	})
	for _, v := range []string{"authvalue1", "sessvalue1", "cookievalue", "postgres-host-1"} {
		if len(s.ScanText("x "+v)) != 1 {
			t.Errorf("%s not detected", v)
		}
	}
	if len(s.ScanText("plainvalue1")) != 0 {
		t.Error("harmless var flagged")
	}
	long := NewScanner([]string{"A_TOKEN=abcdefgh", "B_TOKEN=abcdefghijkl"})
	if got := long.Redact("v=abcdefghijkl"); got != "v="+Redacted {
		t.Errorf("Redact = %q (short value must not leave a tail)", got)
	}
}
