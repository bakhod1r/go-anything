package cfam

import (
	"encoding/json"
	"fmt"
	"strings"
)

// parseSources reads GO_ANYTHING_SOURCES. An environment value cannot hold a
// NUL, and a path can hold spaces, so the value is either a JSON array of
// repo-relative paths (`["a.c","my dir/b.c"]`) or one path. It is never split
// on whitespace.
func parseSources(v string) ([]string, error) {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return nil, nil
	case !strings.HasPrefix(v, "["):
		return []string{v}, nil
	}
	var list []string
	if err := json.Unmarshal([]byte(v), &list); err != nil {
		return nil, fmt.Errorf("GO_ANYTHING_SOURCES: want a JSON array of paths or one path: %w", err)
	}
	for _, s := range list {
		if s == "" {
			return nil, fmt.Errorf("GO_ANYTHING_SOURCES: empty path in the list")
		}
	}
	return list, nil
}
