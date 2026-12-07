package brand

const (
	// Name is the product name.
	Name = "Go Anything"
	// Command is the CLI binary name.
	Command = "go-anything"
	// Module is the Go module path of this repository.
	Module = "github.com/bakhod1r/go-anything"
)

// Version is the tool version. Release builds override it with
// -ldflags "-X github.com/bakhod1r/go-anything/internal/brand.Version=...".
// It is the one package-level variable the link step needs.
var Version = "0.1.0"
