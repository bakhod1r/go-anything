package gate

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// portFiles are the Go files of a unit.
type portFiles struct {
	port  []string // the port's own files: no tests, no generated code
	allGo []string // every .go file the unit owns, tests included, except testdata
}

// skipDirs are directories of a unit directory that hold generated or scratch files.
var skipDirs = map[string]bool{"cmd": true, "cabi": true, "bindings": true, "harness": true, "report": true, ".go-anything": true, "testdata": true}

func findPortFiles(unitDir string) (portFiles, error) {
	var pf portFiles
	err := filepath.WalkDir(unitDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != unitDir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		pf.allGo = append(pf.allGo, path)
		if strings.HasSuffix(d.Name(), "_test.go") || isGenerated(path) {
			return nil
		}
		pf.port = append(pf.port, path)
		return nil
	})
	sort.Strings(pf.port)
	sort.Strings(pf.allGo)
	return pf, err
}

// isGenerated reports whether the file starts with a "Code generated" header.
func isGenerated(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for i := 0; i < 5 && sc.Scan(); i++ {
		if strings.HasPrefix(sc.Text(), "// Code generated") && strings.Contains(sc.Text(), "DO NOT EDIT") {
			return true
		}
	}
	return false
}

// escapeCounts counts the escape-hatch comments in the port files.
func (p portFiles) escapeCounts() map[string]int {
	out := map[string]int{}
	for _, f := range p.port {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, k := range []string{"recorded-literal:", "INFALLIBLE:", "SAFETY:"} {
			out[strings.TrimSuffix(k, ":")] += bytes.Count(data, []byte("// "+k))
		}
	}
	return out
}
