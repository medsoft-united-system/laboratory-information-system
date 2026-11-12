// Package web embeds the UI assets in the executable.
package web

import (
	"embed"
	"html/template"
	"net/http"
)

// files is immutable embedded build data, not runtime application state.
// go:embed requires a package-level variable.
//
//go:embed templates/*.html static/*.js
var files embed.FS

func PageTemplate() (*template.Template, error) {
	return template.ParseFS(files, "templates/*.html")
}

func StaticHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := "perform.js"
		if r.URL.Path == "/static/connection.js" {
			name = "connection.js"
		}
		data, err := files.ReadFile("static/" + name)
		if err != nil {
			http.Error(w, "asset unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(data)
	})
}
