package render

import (
	"strings"
	"testing"
)

func md(t *testing.T, src string) string {
	t.Helper()
	h, err := Markdown([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

func TestMarkdownBasic(t *testing.T) {
	if out := md(t, "# Hi"); !strings.Contains(out, "<h1") {
		t.Fatal(out)
	}
}

func TestMarkdownTable(t *testing.T) {
	if out := md(t, "| a | b |\n|---|---|\n| 1 | 2 |\n"); !strings.Contains(out, "<table>") {
		t.Fatal(out)
	}
}

func TestMarkdownStripsScript(t *testing.T) {
	out := md(t, "<script>alert(1)</script>\n\n[x](javascript:alert(1))\n\n<img src=x onerror=alert(1)>")
	for _, bad := range []string{"<script", "javascript:", "onerror"} {
		if strings.Contains(out, bad) {
			t.Errorf("%s present in %s", bad, out)
		}
	}
}

func TestMarkdownCodeHighlight(t *testing.T) {
	if out := md(t, "```go\nfunc main() {}\n```\n"); !strings.Contains(out, `class="chroma"`) {
		t.Fatal(out)
	}
}

func TestChromaCSS(t *testing.T) {
	if css := ChromaCSS(); !strings.Contains(css, ".chroma") || !strings.Contains(css, "prefers-color-scheme: dark") {
		t.Fatal("css missing")
	}
}
