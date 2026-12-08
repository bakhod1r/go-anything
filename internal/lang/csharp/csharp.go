package csharp

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
)

// New returns the C# plugin. Units are .cs files with a public class named like
// the file; its public static methods are the exports. It needs the .NET 8 SDK.
func New() *script.Script {
	return script.New(script.Config{
		ID:          lang.CS,
		Interpreter: "dotnet",
		Flags:       []string{"run", "-c", "Release", "--no-launch-profile", "-v", "q", "--project"},
		DriverFile:  "Harness/Harness.csproj",
		Driver:      drivers.DotnetProject(),
		Companions:  map[string][]byte{"Program.cs": drivers.DotnetProgram()},
		AfterDriver: []string{"--"},
		UnitEnv:     "GO_ANYTHING_UNIT",
		// No shared servers or node reuse: a build server left by an earlier run, or one that cannot be reached from the
		// sandbox, makes the next build fail ("MSBuild server unavailable"). Each build starts and ends its own processes.
		Env: []string{
			"DOTNET_NOLOGO=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1", "DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1",
			"DOTNET_CLI_USE_MSBUILD_SERVER=0", "MSBUILDDISABLENODEREUSE=1", "DOTNET_ADD_GLOBAL_TOOLS_TO_PATH=0",
		},
		EnvFunc:  privateHome,
		Exts:     []string{".cs"},
		Programs: []string{"dotnet"},
	})
}

// privateHome gives the build its own home and package cache under the temporary directory, which the sandbox
// lets it write to: dotnet writes to HOME and the NuGet cache, and the real ones may be read-only or shared with
// a build that is running at the same time.
func privateHome(_ []string, _ func(string) (string, error)) []string {
	root := filepath.Join(os.TempDir(), "go-anything-dotnet-"+strconv.Itoa(os.Getuid()))
	_ = os.MkdirAll(filepath.Join(root, "home"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "nuget"), 0o755)
	return []string{"DOTNET_CLI_HOME=" + filepath.Join(root, "home"), "NUGET_PACKAGES=" + filepath.Join(root, "nuget")}
}
