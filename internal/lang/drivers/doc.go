// Package drivers embeds the driver programs that run inside the original's
// runtime: one for Node.js and one for Python. Each speaks the subcommands
// exports, record, serve and scan, has no dependencies, and carries its own
// tagged-value codec.
//
// It must not import other internal packages.
package drivers
