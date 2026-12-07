package audit

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"time"

	"github.com/bakhod1r/go-anything/internal/fsutil"
)

// SchemaVersion is the "v" written on every audit line.
const SchemaVersion = 1

// maxLine is the longest audit line the reader accepts.
const maxLine = 16 << 20

// ErrUnsupportedVersion reports an audit line from a newer, unknown schema.
var ErrUnsupportedVersion = errors.New("unsupported audit schema version")

// Event is one audit line.
type Event struct {
	V           int    `json:"v"`
	TS          string `json:"ts"`
	Cmd         string `json:"cmd"`
	Unit        string `json:"unit,omitempty"`
	Pass        bool   `json:"pass"`
	Detail      string `json:"detail,omitempty"`
	PortSHA     string `json:"port_sha,omitempty"`
	CasesHash   string `json:"cases_hash,omitempty"`
	ToolVersion string `json:"tool_version"`
}

// Log appends events to one file. Clock and tool version are injected.
type Log struct {
	Path    string
	Now     func() time.Time
	Version string
}

// Append stamps e with the schema version, time and tool version, then
// appends it as one line. The audit directory is created when missing.
func (l Log) Append(e Event) error {
	e.V = SchemaVersion
	e.TS = l.Now().UTC().Format(time.RFC3339Nano)
	e.ToolVersion = l.Version
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("audit: encode event: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return fsutil.AppendFile(l.Path, append(line, '\n'), 0o644)
}

// Read streams the events in path in file order. A missing file is an empty
// log. The sequence stops after the first error.
func Read(path string) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		f, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil {
			yield(Event{}, fmt.Errorf("audit: %w", err))
			return
		}
		defer func() { _ = f.Close() }()
		for e, err := range decode(f) {
			if !yield(e, err) || err != nil {
				return
			}
		}
	}
}

func decode(r io.Reader) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), maxLine)
		for n := 1; sc.Scan(); n++ {
			line := sc.Bytes()
			if len(line) == 0 {
				continue
			}
			var e Event
			if err := json.Unmarshal(line, &e); err != nil {
				yield(Event{}, fmt.Errorf("audit line %d: %w", n, err))
				return
			}
			if e.V > SchemaVersion {
				yield(Event{}, fmt.Errorf("audit line %d: version %d, this tool reads %d (upgrade go-anything): %w", n, e.V, SchemaVersion, ErrUnsupportedVersion))
				return
			}
			if !yield(e, nil) {
				return
			}
		}
		if err := sc.Err(); err != nil {
			yield(Event{}, fmt.Errorf("audit: %w", err))
		}
	}
}
