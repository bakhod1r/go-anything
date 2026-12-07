package sandbox

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/process"
)

func TestProfile(t *testing.T) {
	tests := []struct {
		name    string
		p       Policy
		want    []string
		notWant []string
	}{
		{"no network", Policy{}, []string{"(deny network*)", "(deny file-write*)"}, []string{"(allow file-write* (subpath"}},
		{"network on", Policy{Network: true}, []string{"(deny file-write*)"}, []string{"(deny network*)"}},
		{"writable sorted", Policy{Writable: []string{"/b", "/a"}}, []string{`(subpath "/a")`, `(subpath "/b")`}, nil},
		{"quoting", Policy{Writable: []string{`/we"ird\dir`}}, []string{`(subpath "/we\"ird\\dir")`}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Profile(tc.p)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("profile lacks %q:\n%s", w, got)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(got, w) {
					t.Errorf("profile has %q:\n%s", w, got)
				}
			}
		})
	}
	if a, b := strings.Index(Profile(Policy{Writable: []string{"/x"}}), "(deny file-write*)"), strings.Index(Profile(Policy{Writable: []string{"/x"}}), `(subpath "/x")`); a > b {
		t.Error("allow must come after the blanket deny")
	}
}

func TestBwrapArgs(t *testing.T) {
	got := BwrapArgs(Policy{Writable: []string{"/w"}})
	want := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--die-with-parent", "--unshare-pid", "--unshare-net", "--bind", "/w", "/w"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if strings.Contains(strings.Join(BwrapArgs(Policy{Network: true}), " "), "--unshare-net") {
		t.Error("network on must not unshare net")
	}
}

func TestParseMode(t *testing.T) {
	for in, want := range map[string]Mode{"": Auto, "auto": Auto, "strict": Strict, "off": Off} {
		if got, err := ParseMode(in); err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	if _, err := ParseMode("loose"); err == nil {
		t.Error("want error")
	}
}

func TestFilterEnv(t *testing.T) {
	env := []string{"PATH=/bin", "SECRET=x", "GO_ANYTHING_MODE=original", "HOME=/h"}
	tests := []struct {
		allow []string
		want  []string
	}{
		{nil, env},
		{[]string{"PATH", "GO_ANYTHING_*"}, []string{"PATH=/bin", "GO_ANYTHING_MODE=original"}},
		{[]string{}, []string{}},
	}
	for _, tc := range tests {
		if got := filterEnv(env, tc.allow); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("allow %v: got %v", tc.allow, got)
		}
	}
}

func TestResolve(t *testing.T) {
	iso := backend{name: "fake", isolates: true, build: func(_ Policy, argv []string, _ string) ([]string, error) {
		return append([]string{"fake", "--"}, argv...), nil
	}}
	none := backend{name: "rlimit"}
	tests := []struct {
		name      string
		mode      Mode
		b         backend
		wantErr   bool
		sandboxed bool
		notice    string
		wrapped   bool
	}{
		{"off", Off, iso, false, false, "off", false},
		{"auto isolated", Auto, iso, false, true, "fake", true},
		{"auto none warns", Auto, none, false, false, "NOT SANDBOXED", true},
		{"strict isolated", Strict, iso, false, true, "fake", true},
		{"strict none refuses", Strict, none, true, false, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, st, err := resolve(tc.mode, DefaultPolicy(), tc.b)
			if tc.wantErr {
				if !errors.Is(err, ErrUnavailable) {
					t.Fatalf("err %v", err)
				}
				return
			}
			if err != nil || st.Sandboxed != tc.sandboxed || !strings.Contains(st.Notice, tc.notice) || (w != nil) != tc.wrapped {
				t.Fatalf("got %+v err %v wrapped %v", st, err, w != nil)
			}
		})
	}
}

func TestWrapSpec(t *testing.T) {
	b := backend{name: "fake", isolates: true, build: func(_ Policy, argv []string, _ string) ([]string, error) {
		return append([]string{"fake", "--"}, argv...), nil
	}}
	p := Policy{MaxOutput: 5, Timeout: 1, EnvAllow: []string{"A"}}
	got, err := wrap(process.Spec{Name: "prog", Args: []string{"x"}, Env: []string{"A=1", "B=2"}}, p, b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "fake" || got.Args[len(got.Args)-2] != "prog" || got.MaxOutput != 5 || got.Timeout != 1 || !reflect.DeepEqual(got.Env, []string{"A=1"}) {
		t.Errorf("got %+v", got)
	}
}

func TestOffChangesNothing(t *testing.T) {
	w, _, err := Resolve(Off, DefaultPolicy())
	if err != nil || w != nil {
		t.Fatal("off must give no wrapper")
	}
	res, err := process.Run(context.Background(), process.Spec{Name: "/bin/echo", Args: []string{"hi"}, Original: true})
	if err != nil || strings.TrimSpace(string(res.Stdout)) != "hi" {
		t.Fatalf("%v %q", err, res.Stdout)
	}
}

func TestOutputCap(t *testing.T) {
	_, err := process.Run(context.Background(), process.Spec{Name: "/bin/sh", Args: []string{"-c", "yes | head -c 100000"}, MaxOutput: 100})
	if !errors.Is(err, process.ErrOutputLimit) {
		t.Fatalf("err %v", err)
	}
}

// TestIntegration proves the real backend blocks a write outside the allowed
// dirs and a network connect, and still allows what the policy allows.
func TestIntegration(t *testing.T) {
	b := detect()
	if !b.isolates {
		t.Skipf("no isolating sandbox backend here (found %q); install sandbox-exec (macOS) or bwrap (Linux) to run this test", b.name)
	}
	nc, err := exec.LookPath("nc")
	if err != nil {
		t.Skip("nc not found; needed for the network check")
	}
	allowed := t.TempDir()
	outside, err := os.MkdirTemp(os.Getenv("HOME"), "ga-sandbox-test-")
	if err != nil {
		t.Skipf("cannot make a dir outside the temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(filepath.Join(outside, "f")); _ = os.Remove(outside) })

	p := Policy{Writable: []string{allowed}}
	w, st, err := resolve(Auto, p, b)
	if err != nil || !st.Sandboxed {
		t.Fatalf("resolve: %+v %v", st, err)
	}
	ctx := process.WithWrapper(context.Background(), process.Wrapper(w))
	run := func(name string, args ...string) error {
		_, rerr := process.Run(ctx, process.Spec{Name: name, Args: args, Original: true})
		return rerr
	}

	if err = run("/bin/sh", "-c", "echo ok > "+filepath.Join(allowed, "f")); err != nil {
		t.Fatalf("write to allowed dir failed: %v", err)
	}
	if err = run("/bin/sh", "-c", "echo no > "+filepath.Join(outside, "f")); err == nil {
		t.Error("write outside the allowed dirs succeeded")
	}
	if _, serr := os.Stat(filepath.Join(outside, "f")); serr == nil {
		t.Error("file outside the allowed dirs exists")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	addr := []string{"-z", "127.0.0.1", itoa(port)}
	if _, err = process.Run(context.Background(), process.Spec{Name: nc, Args: addr}); err != nil {
		t.Skipf("control connect without sandbox failed: %v", err)
	}
	if err := run(nc, addr...); err == nil {
		t.Error("network connect succeeded inside the sandbox")
	}
}

func itoa(n int) string { return intStr(n) }

func intStr(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}
