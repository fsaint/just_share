package render

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Block is one top-level piece of a Markdown document: a paragraph, a heading, a list, a code
// block. The Sources of a document's blocks concatenate to the document exactly. Footnotes, when
// there are any, come as a last block with an empty Source.
type Block struct {
	Source string
	HTML   template.HTML
}

// Key is how a block is identified across versions and in comment quotes: its source with
// line endings normalized and surrounding whitespace removed.
func Key(source string) string {
	return strings.TrimSpace(strings.ReplaceAll(source, "\r\n", "\n"))
}

// Blocks splits a document into its top-level blocks. The document is parsed once, so reference
// links, footnotes and heading ids resolve as they do in Markdown; each block is then rendered
// and sanitized on its own.
func Blocks(src []byte) ([]Block, error) {
	doc := mdEngine.Parser().Parse(text.NewReader(src))
	type part struct {
		start int
		html  bytes.Buffer
	}
	var parts []*part
	var notes bytes.Buffer
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		var buf bytes.Buffer
		if err := mdEngine.Renderer().Render(&buf, src, n); err != nil {
			return nil, err
		}
		if n.Kind() == east.KindFootnoteList {
			// Footnotes are gathered from wherever they were defined and rendered at the end:
			// they have no place of their own in the source.
			notes.Write(buf.Bytes())
			continue
		}
		start := nodeStart(n, src)
		if len(parts) == 0 {
			start = 0 // anything before the first block belongs to it
		} else if last := parts[len(parts)-1]; start <= last.start {
			// No usable position (a thematic break): keep it with the block before it.
			last.html.Write(buf.Bytes())
			continue
		}
		p := &part{start: start}
		p.html.Write(buf.Bytes())
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		if len(src) == 0 {
			return nil, nil
		}
		return []Block{{Source: string(src), HTML: blockHTML(notes.Bytes())}}, nil
	}
	out := make([]Block, len(parts), len(parts)+1)
	for i, p := range parts {
		end := len(src)
		if i+1 < len(parts) {
			end = parts[i+1].start
		}
		out[i] = Block{Source: string(src[p.start:end]), HTML: blockHTML(p.html.Bytes())}
	}
	if notes.Len() > 0 {
		// A last block with no source of its own, so the Sources still add up to the document.
		out = append(out, Block{HTML: blockHTML(notes.Bytes())})
	}
	return out, nil
}

// blockHTML sanitizes one block's HTML and makes it well formed. Raw HTML in a document can
// leave a block with tags that open or close nothing ("</div>", a lone "<details>"); each block
// is placed in a wrapper of its own, so it must not be able to close that wrapper or swallow
// what follows it.
func blockHTML(raw []byte) template.HTML {
	clean := policy.SanitizeBytes(raw)
	nodes, err := html.ParseFragment(bytes.NewReader(clean), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return template.HTML(template.HTMLEscapeString(string(clean)))
	}
	var buf bytes.Buffer
	for _, n := range nodes {
		if err := html.Render(&buf, n); err != nil {
			return template.HTML(template.HTMLEscapeString(string(clean)))
		}
	}
	return template.HTML(buf.Bytes())
}

// nodeStart returns the offset of the line on which n begins, or -1 when it has no position.
func nodeStart(n ast.Node, src []byte) int {
	min := -1
	see := func(p int) {
		if p >= 0 && p <= len(src) && (min < 0 || p < min) {
			min = p
		}
	}
	ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		see(c.Pos())
		if c.Type() == ast.TypeBlock {
			if l := c.Lines(); l != nil && l.Len() > 0 {
				see(l.At(0).Start)
			}
			if f, ok := c.(*ast.FencedCodeBlock); ok && f.Info != nil {
				see(f.Info.Segment.Start)
			}
		}
		if t, ok := c.(*ast.Text); ok {
			see(t.Segment.Start)
		}
		return ast.WalkContinue, nil
	})
	if min < 0 {
		return -1
	}
	return bytes.LastIndexByte(src[:min], '\n') + 1
}
