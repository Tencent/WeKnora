// Package websitedocs embeds the bundled Chinese Lite handbook pages so the
// server can answer product questions from the docs of its own version.
package websitedocs

import "embed"

// Pages holds the bundled Markdown pages, named "<section>/<page>.md".
//
//go:embed 01-getting-started/*.md 03-features/*.md 04-api/*.md 06-development/*.md
var Pages embed.FS
