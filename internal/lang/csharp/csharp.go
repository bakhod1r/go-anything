package csharp

import (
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
		Env:         []string{"DOTNET_NOLOGO=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1", "DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1"},
		Exts:        []string{".cs"},
		Programs:    []string{"dotnet"},
	})
}
