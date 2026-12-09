// Package templates embeds the built-in project templates. Each template is a
// subdirectory with a template.yaml; anything else in this directory (this
// file, README.md) is ignored by the builtin source.
//
// Only app imports this package; it passes FS to internal/templates.
package templates

import "embed"

// FS holds the built-in templates.
//
//go:embed *
var FS embed.FS
