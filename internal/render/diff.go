package render

import (
	"html"
	"html/template"
	"regexp"
	"strings"
)

// DiffBlock is one block of a comparison between two versions of a document.
// Op is "same", "add", "del" or "edit". Same, added and removed blocks carry their rendered
// HTML; an edited block carries its escaped source with word-level <del> and <ins> marks.
type DiffBlock struct {
	Op   string
	HTML template.HTML
}

// maxLCSCells bounds the memory of one comparison; past it the inputs are treated as unrelated.
const maxLCSCells = 4 << 20

// editSimilarity is the share of words two blocks must have in common to be shown as one
// edited block instead of a removal and an addition.
const editSimilarity = 0.4

// Diff compares two versions of a Markdown document block by block.
func Diff(old, new []byte) ([]DiffBlock, error) {
	ob, err := Blocks(old)
	if err != nil {
		return nil, err
	}
	nb, err := Blocks(new)
	if err != nil {
		return nil, err
	}
	keys := func(bs []Block) []string {
		out := make([]string, len(bs))
		for i, b := range bs {
			out[i] = Key(b.Source)
		}
		return out
	}
	ok, nk := keys(ob), keys(nb)
	var out []DiffBlock
	i, j := 0, 0
	flush := func(oi, nj int) { // blocks ob[i:oi] were removed and nb[j:nj] added
		for i < oi && j < nj {
			if h, yes := wordDiff(ok[i], nk[j]); yes {
				out = append(out, DiffBlock{Op: "edit", HTML: h})
				i, j = i+1, j+1
				continue
			}
			break
		}
		for ; i < oi; i++ {
			out = append(out, DiffBlock{Op: "del", HTML: ob[i].HTML})
		}
		for ; j < nj; j++ {
			out = append(out, DiffBlock{Op: "add", HTML: nb[j].HTML})
		}
	}
	for _, m := range lcs(ok, nk) {
		flush(m[0], m[1])
		out = append(out, DiffBlock{Op: "same", HTML: nb[j].HTML})
		i, j = i+1, j+1
	}
	flush(len(ob), len(nb))
	return out, nil
}

// Changed reports whether a diff contains anything but unchanged blocks.
func Changed(d []DiffBlock) bool {
	for _, b := range d {
		if b.Op != "same" {
			return true
		}
	}
	return false
}

var tokenRe = regexp.MustCompile(`\s+|[^\s]+`)

// wordDiff marks up the change from a to b word by word. It reports false when the two have
// too little in common to read as an edit of the same block.
func wordDiff(a, b string) (template.HTML, bool) {
	at, bt := tokenRe.FindAllString(a, -1), tokenRe.FindAllString(b, -1)
	words := func(ts []string) int {
		n := 0
		for _, t := range ts {
			if strings.TrimSpace(t) != "" {
				n++
			}
		}
		return n
	}
	match := lcs(at, bt)
	common := 0
	for _, m := range match {
		if strings.TrimSpace(at[m[0]]) != "" {
			common++
		}
	}
	if most := max(words(at), words(bt)); most == 0 || float64(common)/float64(most) < editSimilarity {
		return "", false
	}
	var sb strings.Builder
	i, j := 0, 0
	span := func(tag string, ts []string) {
		if s := strings.Join(ts, ""); s != "" {
			sb.WriteString("<" + tag + ">" + html.EscapeString(s) + "</" + tag + ">")
		}
	}
	for _, m := range match {
		span("del", at[i:m[0]])
		span("ins", bt[j:m[1]])
		sb.WriteString(html.EscapeString(at[m[0]]))
		i, j = m[0]+1, m[1]+1
	}
	span("del", at[i:])
	span("ins", bt[j:])
	return template.HTML(`<pre class="srcdiff">` + sb.String() + `</pre>`), true
}

// lcs returns the index pairs of a longest common subsequence of a and b, in order.
func lcs(a, b []string) [][2]int {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out [][2]int
	for k := 0; k < pre; k++ {
		out = append(out, [2]int{k, k})
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if n, m := len(am), len(bm); n > 0 && m > 0 && n*m <= maxLCSCells {
		w := m + 1
		t := make([]int32, (n+1)*w)
		for x := n - 1; x >= 0; x-- {
			for y := m - 1; y >= 0; y-- {
				switch {
				case am[x] == bm[y]:
					t[x*w+y] = t[(x+1)*w+y+1] + 1
				case t[(x+1)*w+y] >= t[x*w+y+1]:
					t[x*w+y] = t[(x+1)*w+y]
				default:
					t[x*w+y] = t[x*w+y+1]
				}
			}
		}
		for x, y := 0, 0; x < n && y < m; {
			switch {
			case am[x] == bm[y]:
				out = append(out, [2]int{pre + x, pre + y})
				x, y = x+1, y+1
			case t[(x+1)*w+y] >= t[x*w+y+1]:
				x++
			default:
				y++
			}
		}
	}
	for k := suf; k > 0; k-- {
		out = append(out, [2]int{len(a) - k, len(b) - k})
	}
	return out
}
