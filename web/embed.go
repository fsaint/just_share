// Package web embeds viewer templates and static assets.
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
)

//go:embed templates/*.tmpl
var templatesFS embed.FS

//go:embed static/viewer.css
var ViewerCSS []byte

//go:embed static/collab.js
var CollabJS []byte

// AssetV changes whenever a static asset does. Pages put it in asset URLs (?v=...) so a deploy is
// never served yesterday's stylesheet from a browser or CDN cache.
var AssetV = func() string {
	h := sha256.Sum256(append(append([]byte{}, ViewerCSS...), CollabJS...))
	return hex.EncodeToString(h[:6])
}()

// Templates maps a page name to a template set (layout + that page's "content").
var Templates = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, name := range []string{"html", "markdown", "text", "image", "video", "document", "file", "gone", "uploading", "preview", "collab"} {
		out[name] = template.Must(template.ParseFS(templatesFS, "templates/layout.tmpl", "templates/"+name+".tmpl"))
	}
	return out
}()
