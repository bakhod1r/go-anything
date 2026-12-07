package textkit

import "strings"

// Slugify ports slugify: lower case, runs of other characters become one hyphen.
func Slugify(text string) (string, error) {
	// Python lower() turns U+0130 into i followed by a combining dot; Go's mapping gives a plain i.
	lowered := strings.ToLower(strings.ReplaceAll(text, "\u0130", "i\u0307"))
	var b strings.Builder
	pending := false
	for _, r := range lowered {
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

// Shout ports shout: upper case (the sharp s becomes SS, as in Python) and an exclamation mark.
func Shout(text string) (string, error) {
	return strings.ToUpper(strings.ReplaceAll(text, "ß", "SS")) + "!", nil
}
