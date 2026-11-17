package server

import (
	"strings"
	"testing"

	"github.com/fsaint/justshare/internal/share"
)

// A browser opening a raw video link (Sec-Fetch-Dest: document) gets a player page, not the bare file.
func TestRawVideoDocumentGetsPlayerPage(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindVideo, "clip.mp4", "video/mp4"), "0123456789").Manifest
	r := e.do("GET", "/"+m.Slug+"/raw/clip.mp4", "", nil, "Sec-Fetch-Dest", "document")
	body := readBody(r)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatal(r.Status, r.Header.Get("Content-Type"))
	}
	if strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("player page must not carry the raw sandbox CSP")
	}
	if !strings.Contains(body, "<video") || !strings.Contains(body, "playsinline") || !strings.Contains(body, `name="viewport"`) {
		t.Fatal(body)
	}
	if !strings.Contains(r.Header.Get("Vary"), "Sec-Fetch-Dest") {
		t.Fatal("missing Vary: Sec-Fetch-Dest")
	}
	// The <video> src is ticketed and returns the file (with ranges) to the media element.
	u := assetURL(t, body)
	if u.Query().Get("t") == "" {
		t.Fatal("video src has no ticket:", u)
	}
	v := e.do("GET", u.RequestURI(), "", nil, "Sec-Fetch-Dest", "video", "Range", "bytes=0-1")
	if v.StatusCode != 206 || v.Header.Get("Content-Type") != "video/mp4" || readBody(v) != "01" {
		t.Fatal(v.Status, v.Header.Get("Content-Type"))
	}
}

// Media elements, curl and unfurlers still get the bare file.
func TestRawVideoNonDocumentGetsFile(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindVideo, "clip.mp4", "video/mp4"), "0123456789").Manifest
	for _, dest := range []string{"", "video", "empty"} {
		r := e.do("GET", "/"+m.Slug+"/raw/clip.mp4", "", nil, "Sec-Fetch-Dest", dest)
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != "video/mp4" || readBody(r) != "0123456789" {
			t.Fatalf("dest %q: %s %s", dest, r.Status, r.Header.Get("Content-Type"))
		}
	}
}

// ?download=1 (and the older ?dl=1) always returns the file as an attachment, even for a document navigation.
func TestRawVideoDownloadIsAttachment(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindVideo, "clip.mp4", "video/mp4"), "0123456789").Manifest
	for _, q := range []string{"download=1", "dl=1"} {
		r := e.do("GET", "/"+m.Slug+"/raw/clip.mp4?"+q, "", nil, "Sec-Fetch-Dest", "document")
		if r.Header.Get("Content-Type") != "video/mp4" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") {
			t.Fatalf("%s: %s %s", q, r.Header.Get("Content-Type"), r.Header.Get("Content-Disposition"))
		}
	}
}

// Opening the player of a --once video uses its one view; the video itself still loads and seeks.
func TestRawVideoPlayerOnceShare(t *testing.T) {
	e := newTestServer(t)
	one := 1
	rq := req(share.KindVideo, "clip.mp4", "video/mp4")
	rq.MaxViews = &one
	m := e.publish(rq, "0123456789").Manifest
	body := readBody(e.do("GET", "/"+m.Slug+"/raw/clip.mp4", "", nil, "Sec-Fetch-Dest", "document"))
	u := assetURL(t, body)
	for i := 0; i < 3; i++ {
		if v := e.do("GET", u.RequestURI(), "", nil, "Sec-Fetch-Dest", "video"); v.StatusCode != 200 {
			t.Fatal("ticketed video fetch:", v.Status)
		}
	}
	if r := e.do("GET", "/"+m.Slug+"/raw/clip.mp4", "", nil, "Sec-Fetch-Dest", "document"); r.StatusCode != 410 {
		t.Fatal("second open:", r.Status)
	}
}

// Non-video raw files are unaffected by Sec-Fetch-Dest.
func TestRawImageDocumentStillFile(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindImage, "a.png", "image/png"), "PNGDATA").Manifest
	r := e.do("GET", "/"+m.Slug+"/raw", "", nil, "Sec-Fetch-Dest", "document")
	if r.Header.Get("Content-Type") != "image/png" || readBody(r) != "PNGDATA" {
		t.Fatal(r.Header.Get("Content-Type"))
	}
}

// The player shares its URL with the raw file, and Cloudflare caches .mp4 paths while ignoring
// Vary, so HTML pages must never be stored by a shared cache.
func TestHTMLPagesAreNotCacheable(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindVideo, "clip.mp4", "video/mp4"), "0123456789").Manifest
	for _, p := range []string{"/" + m.Slug + "/raw/clip.mp4", "/" + m.Slug, "/nope404"} {
		r := e.do("GET", p, "", nil, "Sec-Fetch-Dest", "document")
		if cc := r.Header.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
			t.Fatalf("%s: Cache-Control %q", p, cc)
		}
	}
}
