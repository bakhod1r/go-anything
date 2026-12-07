// Package skills embeds the go-anything agent skill so `go-anything setup` can
// install it without the source tree.
package skills

import "embed"

// FS holds the skill under go-anything/: SKILL.md, languages/ and whole-app.md.
//
//go:embed all:go-anything
var FS embed.FS
