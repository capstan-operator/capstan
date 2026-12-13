// Package stubs embeds the templates that make:resource, make:settings and make:version render.
package stubs

import "embed"

// FS holds the templates of the generated files.
//
//go:embed *.tmpl
var FS embed.FS
