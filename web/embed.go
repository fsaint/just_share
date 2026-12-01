// Package web embeds viewer templates and static assets.
package web

import (
	"embed"
	"html/template"
)

//go:embed templates/*.tmpl
var templatesFS embed.FS

//go:embed static/viewer.css
var ViewerCSS []byte

//go:embed static/collab.js
var CollabJS []byte

// Templates maps a page name to a template set (layout + that page's "content").
var Templates = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, name := range []string{"html", "markdown", "text", "image", "video", "document", "file", "gone", "uploading", "preview", "collab"} {
		out[name] = template.Must(template.ParseFS(templatesFS, "templates/layout.tmpl", "templates/"+name+".tmpl"))
	}
	return out
}()
