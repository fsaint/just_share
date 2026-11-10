package share

import (
	"regexp"
	"testing"
	"time"
)

func TestNewSlug(t *testing.T) {
	s := NewSlug()
	if len(s) != 8 || !regexp.MustCompile(`^[0-9A-Za-z]{8}$`).MatchString(s) {
		t.Fatal(s)
	}
	if NewSlug() == s {
		t.Fatal("not random")
	}
}

func TestValidCustomSlug(t *testing.T) {
	for _, ok := range []string{"q3-report", "abc"} {
		if !ValidCustomSlug(ok) {
			t.Error(ok)
		}
	}
	for _, bad := range []string{"ab", "-abc", "Q3", "a/b", "v1", "raw", "llms.txt", "mcp", "healthz", "static"} {
		if ValidCustomSlug(bad) {
			t.Error(bad)
		}
	}
}

func TestDetectKind(t *testing.T) {
	cases := map[[2]string]Kind{
		{"r.html", ""}: KindHTML, {"r.htm", ""}: KindHTML, {"n.md", ""}: KindMarkdown, {"n.markdown", ""}: KindMarkdown,
		{"a.png", ""}: KindImage, {"a.JPG", ""}: KindImage, {"a.webp", ""}: KindImage, {"v.mp4", ""}: KindVideo, {"v.mov", ""}: KindVideo,
		{"x.txt", ""}: KindText, {"x.zip", ""}: KindFile, {"c.pdf", ""}: KindDocument, {"c.DOCX", ""}: KindDocument, {"s.xlsx", ""}: KindDocument,
		{"noext", "application/pdf"}: KindDocument, {"noext", "image/png"}: KindImage, {"noext", ""}: KindFile,
	}
	for in, want := range cases {
		if got := DetectKind(in[0], in[1]); got != want {
			t.Errorf("%v: got %s want %s", in, got, want)
		}
	}
}

func TestParseTTL(t *testing.T) {
	for in, want := range map[string]time.Duration{"90m": 90 * time.Minute, "24h": 24 * time.Hour, "7d": 168 * time.Hour, "2w": 336 * time.Hour} {
		got, err := ParseTTL(in)
		if err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "0", "-1h", "abc", "d"} {
		if _, err := ParseTTL(bad); err == nil {
			t.Error(bad)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"5GB": 5 << 30, "100MB": 100 << 20, "512KB": 512 << 10, "1024": 1024, "2gb": 2 << 30} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("%s: %d %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "GB", "-1MB", "1.5GB", "0"} {
		if _, err := ParseSize(bad); err == nil {
			t.Error(bad)
		}
	}
}
