// Package lessons embeds the lesson files.
package lessons

import "embed"

// FS holds the embedded *.toml lesson files.
//
//go:embed *.toml
var FS embed.FS
