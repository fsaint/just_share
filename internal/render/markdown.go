// Package render turns share content into safe HTML.
package render

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"
)

var mdEngine = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote,
		highlighting.NewHighlighting(highlighting.WithFormatOptions(chromahtml.WithClasses(true)))),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	// Raw HTML is allowed through goldmark and then sanitized by bluemonday.
	goldmark.WithRendererOptions(gmhtml.WithUnsafe()),
)

var policy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^[a-zA-Z0-9 _-]+$`)).OnElements("code", "span", "pre", "div")
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)).OnElements("h1", "h2", "h3", "h4", "h5", "h6", "li", "sup", "a")
	p.AllowAttrs("checked", "disabled", "type").OnElements("input")
	return p
}()

// Markdown renders GFM to sanitized HTML.
func Markdown(src []byte) (template.HTML, error) {
	var buf bytes.Buffer
	if err := mdEngine.Convert(src, &buf); err != nil {
		return "", err
	}
	return template.HTML(policy.SanitizeBytes(buf.Bytes())), nil
}

// ChromaCSS returns highlight CSS for light (github) and dark (github-dark) themes.
func ChromaCSS() string {
	f := chromahtml.New(chromahtml.WithClasses(true))
	var light, dark bytes.Buffer
	f.WriteCSS(&light, styles.Get("github"))
	f.WriteCSS(&dark, styles.Get("github-dark"))
	return light.String() + "\n@media (prefers-color-scheme: dark) {\n" + strings.TrimSpace(dark.String()) + "\n}\n"
}
