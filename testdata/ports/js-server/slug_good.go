package slug

import (
	"strings"

	"goanything.local/js-server/internal/garuntime"
)

// Slugify ports slugify: lower case, runs of other characters become one hyphen.
func Slugify(text garuntime.Value) (garuntime.Value, error) {
	s, ok := text.(string)
	if !ok {
		return nil, garuntime.Errorf("TypeError", "text must be a string")
	}
	var b strings.Builder
	pending := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if pending && b.Len() > 0 {
				b.WriteByte('-')
			}
			pending = false
			b.WriteRune(r)
			continue
		}
		pending = true
	}
	return b.String(), nil
}
