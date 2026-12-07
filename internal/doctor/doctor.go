package doctor

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/process"
	"github.com/bakhod1r/go-anything/internal/setup"
)

// Item is the state of one tool.
type Item struct {
	Name     string `json:"name"`
	For      string `json:"for"` // what the tool is needed for
	Required bool   `json:"required"`
	Found    bool   `json:"found"`
	Path     string `json:"path,omitempty"`
	Version  string `json:"version,omitempty"`
	Fix      string `json:"fix,omitempty"` // set when the tool is missing
}

// Env supplies the two side effects doctor needs, so tests can fake them.
type Env struct {
	// LookPath finds a program on PATH, like exec.LookPath.
	LookPath func(name string) (string, error)
	// Version runs path with args and returns its combined output.
	Version func(ctx context.Context, path string, args []string) string
	// Home is the home directory whose agent config doctor reads. Empty skips
	// the agent items.
	Home string
}

// DefaultEnv uses the real PATH and runs tools with a short timeout.
func DefaultEnv() Env {
	return Env{LookPath: exec.LookPath, Version: probeVersion}
}

type tool struct {
	name     string
	purpose  string
	required bool
	args     []string // arguments that print a version; nil skips the probe
	fix      string
}

// tools lists everything doctor checks, in output order.
func tools() []tool {
	return []tool{
		{"node", "JavaScript and TypeScript units", false, []string{"--version"}, "install Node.js 22.18 or newer from https://nodejs.org (24+ recommended)"},
		{"python3", "Python units", false, []string{"--version"}, "install Python 3.9 or newer from https://python.org"},
		{"php", "PHP units", false, []string{"--version"}, "install PHP 8.1 or newer (brew install php, apt install php-cli)"},
		{"ruby", "Ruby units", false, []string{"--version"}, "install Ruby 3.1 or newer (brew install ruby, apt install ruby)"},
		{"java", "Java and Kotlin units", false, []string{"-version"}, "install a JDK 17 or newer, such as Temurin from https://adoptium.net"},
		{"kotlinc", "Kotlin units (optional)", false, []string{"-version"}, "install the Kotlin compiler (brew install kotlin) when you port Kotlin"},
		{"dotnet", "C# units", false, []string{"--version"}, "install the .NET 8 SDK from https://dot.net"},
		{"cc", "C units", false, []string{"--version"}, "install a C11 compiler (xcode-select --install, apt install build-essential)"},
		{"c++", "C++ units", false, []string{"--version"}, "install a C++17 compiler (xcode-select --install, apt install build-essential)"},
		{"cargo", "Rust units", false, []string{"--version"}, "install Rust stable with rustup from https://rustup.rs"},
		{"gofmt", "the gofmt gate check", true, nil, "install the Go toolchain from https://go.dev/dl (gofmt ships with it)"},
		{"staticcheck", "the vet gate check (optional)", false, []string{"-version"}, "go install honnef.co/go/tools/cmd/staticcheck@latest"},
	}
}

// Run checks every tool and returns the items in a fixed order.
func Run(ctx context.Context, env Env) []Item {
	ts := tools()
	items := make([]Item, 0, len(ts))
	for _, t := range ts {
		it := Item{Name: t.name, For: t.purpose, Required: t.required}
		path, err := env.LookPath(t.name)
		if err != nil {
			it.Fix = t.fix
			items = append(items, it)
			continue
		}
		it.Found, it.Path = true, path
		if t.args != nil && ctx.Err() == nil {
			it.Version = env.Version(ctx, path, t.args)
			if it.Version == "" { // on PATH but it cannot run: a shim for a toolchain that is not installed
				it.Found = false
				it.Fix = fmt.Sprintf("%s is on PATH at %s but `%s %s` fails: %s", t.name, path, t.name, strings.Join(t.args, " "), t.fix)
			}
		}
		items = append(items, it)
	}
	if env.Home != "" {
		for _, st := range setup.Status(env.Home) {
			it := Item{Name: "agent-" + string(st.Agent), For: "the go-anything skill and MCP entry (" + st.Detail + ")", Found: st.Configured, Path: st.Detail}
			if !st.Configured {
				it.Fix = "go-anything setup --agent " + string(st.Agent)
			}
			items = append(items, it)
		}
	}
	return items
}

// MissingRequired reports whether a required tool is absent.
func MissingRequired(items []Item) bool {
	for _, it := range items {
		if it.Required && !it.Found {
			return true
		}
	}
	return false
}

func probeVersion(ctx context.Context, path string, args []string) string {
	res, err := process.Run(ctx, process.Spec{Name: path, Args: args, Timeout: 5 * time.Second})
	if err != nil { // a tool that exits non-zero or cannot start has no usable version
		return ""
	}
	out := string(res.Stdout)
	if strings.TrimSpace(out) == "" {
		out = string(res.Stderr) // java and kotlinc print the version on stderr
	}
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
