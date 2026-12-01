package render

import (
	"strings"
	"testing"
)

const sampleDoc = "# Title\n\nFirst paragraph with a [ref link][r] and a note[^1].\n\n" +
	"- one\n- two\n\n```go\nfmt.Println(\"hi\")\n```\n\n> quoted\n\n---\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n" +
	"Last paragraph.\n\n[r]: https://example.com\n[^1]: The note.\n"

func TestBlocksConcatenate(t *testing.T) {
	for _, src := range []string{sampleDoc, "", "\n\n", "one line", "\n\nleading blank\n\ntext\n", "a\r\n\r\nb\r\n"} {
		bs, err := Blocks([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		var sb strings.Builder
		for _, b := range bs {
			sb.WriteString(b.Source)
		}
		if sb.String() != src {
			t.Fatalf("sources of %q concatenate to %q", src, sb.String())
		}
	}
}

func TestBlocksRenderLikeWhole(t *testing.T) {
	whole, err := Markdown([]byte(sampleDoc))
	if err != nil {
		t.Fatal(err)
	}
	bs, _ := Blocks([]byte(sampleDoc))
	var sb strings.Builder
	for _, b := range bs {
		sb.WriteString(string(b.HTML))
	}
	if sb.String() != string(whole) {
		t.Fatalf("blocks render differently from the whole document\nblocks: %s\nwhole:  %s", sb.String(), whole)
	}
	for _, want := range []string{`href="https://example.com"`, "The note.", "chroma", "<table>", "<blockquote>"} {
		if !strings.Contains(sb.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	if len(bs) < 6 {
		t.Fatalf("expected the document to split into several blocks, got %d", len(bs))
	}
	if Key(bs[0].Source) != "# Title" {
		t.Fatalf("first block %q", bs[0].Source)
	}
}

func TestDiffAddDelEdit(t *testing.T) {
	old := "# Plan\n\nThe launch is planned for March, pending review.\n\nThis paragraph goes away.\n\nUnchanged end.\n"
	new := "# Plan\n\nThe launch is planned for April, pending review.\n\nUnchanged end.\n\nA brand new paragraph.\n"
	d, err := Diff([]byte(old), []byte(new))
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, b := range d {
		ops = append(ops, b.Op)
	}
	if got := strings.Join(ops, ","); got != "same,edit,del,same,add" {
		t.Fatalf("ops %s", got)
	}
	if h := string(d[1].HTML); !strings.Contains(h, "<del>March,</del>") || !strings.Contains(h, "<ins>April,</ins>") {
		t.Fatalf("edit html %s", h)
	}
	if !strings.Contains(string(d[2].HTML), "goes away") || !strings.Contains(string(d[4].HTML), "brand new") {
		t.Fatalf("del/add html: %s / %s", d[2].HTML, d[4].HTML)
	}
	if !Changed(d) {
		t.Fatal("Changed is false")
	}
}

func TestDiffUnrelatedBlocksAreNotAnEdit(t *testing.T) {
	d, _ := Diff([]byte("Alpha beta gamma delta.\n"), []byte("Completely different words here now.\n"))
	if len(d) != 2 || d[0].Op != "del" || d[1].Op != "add" {
		t.Fatalf("%+v", d)
	}
}

func TestDiffIgnoresTrailingWhitespace(t *testing.T) {
	old := "# A\n\nOne.\n\nTwo.\n"
	for _, new := range []string{"# A\r\n\r\nOne.\r\n\r\nTwo.\r\n", "# A\n\nOne.\n\nTwo.", "# A\n\n\nOne.\n\nTwo.\n\n\n"} {
		d, _ := Diff([]byte(old), []byte(new))
		if Changed(d) {
			t.Fatalf("whitespace-only change reported for %q: %+v", new, d)
		}
	}
}

func TestDiffNoChangesAndEmpty(t *testing.T) {
	if d, _ := Diff([]byte(sampleDoc), []byte(sampleDoc)); Changed(d) || len(d) == 0 {
		t.Fatalf("%+v", d)
	}
	if d, _ := Diff(nil, []byte("new\n")); len(d) != 1 || d[0].Op != "add" {
		t.Fatalf("%+v", d)
	}
	if d, _ := Diff([]byte("old\n"), nil); len(d) != 1 || d[0].Op != "del" {
		t.Fatalf("%+v", d)
	}
}

func TestDiffEscapesSource(t *testing.T) {
	d, _ := Diff([]byte("Some text with <script>alert(1)</script> in it here.\n"), []byte("Some text with <script>alert(2)</script> in it here.\n"))
	if len(d) != 1 || d[0].Op != "edit" {
		t.Fatalf("%+v", d)
	}
	if h := string(d[0].HTML); strings.Contains(h, "<script>") || !strings.Contains(h, "&lt;script&gt;") {
		t.Fatalf("unescaped: %s", h)
	}
}

func TestDiffFootnotesDoNotMove(t *testing.T) {
	old := "Text with a note[^1].\n\n[^1]: The note.\n"
	new := old + "\nA paragraph added after the note.\n"
	d, _ := Diff([]byte(old), []byte(new))
	var ops []string
	for _, b := range d {
		ops = append(ops, b.Op)
	}
	if got := strings.Join(ops, ","); got != "same,add,same" {
		t.Fatalf("ops %s: %+v", got, d)
	}
	bs, _ := Blocks([]byte(new))
	if last := bs[len(bs)-1]; last.Source != "" || !strings.Contains(string(last.HTML), "The note.") {
		t.Fatalf("footnotes should be a last block without source: %+v", last)
	}
}
