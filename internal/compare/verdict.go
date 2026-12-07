package compare

import (
	"fmt"
	"strconv"
	"strings"
)

// Loosening lists what makes a verdict weaker than an exact comparison.
type Loosening struct {
	Options       Options
	KnownDiffs    int // known differences applied
	DroppedInputs int // inputs dropped (nondeterministic or accepted as dropped)
}

// Header is the first line of every verdict: "comparison: exact", or
// "comparison loosened: float tolerance 1e-9, key order ignored, ...".
func (l Loosening) Header() string {
	var parts []string
	if t := l.Options.FloatTolerance; t > 0 {
		parts = append(parts, "float tolerance "+formatTolerance(t))
	}
	if l.Options.IgnoreKeyOrder {
		parts = append(parts, "key order ignored")
	}
	if l.KnownDiffs > 0 {
		parts = append(parts, plural(l.KnownDiffs, "known difference", "known differences"))
	}
	if l.DroppedInputs > 0 {
		parts = append(parts, plural(l.DroppedInputs, "input dropped", "inputs dropped"))
	}
	if len(parts) == 0 {
		return "comparison: exact"
	}
	return "comparison loosened: " + strings.Join(parts, ", ")
}

// MessagesNote is the line that follows the header when error messages are
// not compared. It is empty when messages are compared or no case threw.
func MessagesNote(o Options, errCases int) string {
	if o.Messages || errCases == 0 {
		return ""
	}
	return fmt.Sprintf("error messages not compared: %d", errCases)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// formatTolerance prints 1e-9 rather than Go's 1e-09.
func formatTolerance(t float64) string {
	s := strconv.FormatFloat(t, 'g', -1, 64)
	s = strings.Replace(s, "e-0", "e-", 1)
	return strings.Replace(s, "e+0", "e+", 1)
}
