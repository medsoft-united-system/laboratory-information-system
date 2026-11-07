// Package web embeds the UI assets in the executable.
package web

import (
	"embed"
	"html/template"
)

// files is immutable embedded build data, not runtime application state.
// go:embed requires a package-level variable.
//
//go:embed templates/*.html
var files embed.FS

func PageTemplate() (*template.Template, error) {
	return template.ParseFS(files, "templates/page.html")
}
