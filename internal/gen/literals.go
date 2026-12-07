package gen

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	dqLiteral = regexp.MustCompile(`"((?:[^"\\\n]|\\.)*)"`)
	sqLiteral = regexp.MustCompile(`'((?:[^'\\\n]|\\.)*)'`)
	// A JavaScript regular expression literal: after an operator or an opening bracket, then flags.
	reLiteral = regexp.MustCompile(`(?:^|[=(,:!&|?{;\[]\s*|return\s+)/((?:[^/\\\n\[]|\\.|\[(?:[^\]\\\n]|\\.)*\])+)/[dgimsuvy]*`)
	reWord    = regexp.MustCompile(`[A-Za-z0-9]{2,}`)
)

const (
	maxLiteralLen = 40
	maxFound      = 400 // literals kept from a source before the cap in the pool
)

// SourceLiterals returns the short string literals of a unit's source, and the words, class
// members and escapes of its regular expressions, sorted and without duplicates. A function that
// splits, matches or looks things up is most likely to go wrong on exactly these strings. The
// result depends only on src.
func SourceLiterals(src string) []string {
	seen := map[string]bool{}
	add := func(s string) {
		if s == "" || len(s) > maxLiteralLen || !utf8.ValidString(s) || strings.ContainsAny(s, "\x00\r") {
			return
		}
		seen[s] = true
	}
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") {
			continue
		}
		for _, m := range dqLiteral.FindAllStringSubmatch(line, -1) {
			if s, err := strconv.Unquote(`"` + m[1] + `"`); err == nil {
				add(s)
			}
		}
		for _, m := range sqLiteral.FindAllStringSubmatch(line, -1) {
			add(strings.NewReplacer(`\'`, `'`, `\\`, `\`, `\n`, "\n", `\t`, "\t").Replace(m[1]))
		}
		for _, m := range reLiteral.FindAllStringSubmatch(line, -1) {
			for _, w := range reWord.FindAllString(m[1], -1) {
				add(w)
			}
			for esc, sample := range map[string]string{`\s`: " \t", `\d`: "7", `\n`: "\n", `\.`: ".", `\w`: "_"} {
				if strings.Contains(m[1], esc) {
					add(sample)
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	if len(out) > maxFound {
		out = out[:maxFound]
	}
	return out
}
