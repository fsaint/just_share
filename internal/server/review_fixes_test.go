package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/share"
)

// Critical 1: a sha mismatch must never delete a blob that existing shares reference.
func TestUploadSHAMismatchKeepsExistingBlob(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindText, "a.txt", "text/plain"), "victim").Manifest
	loc := e.tusCreate(sha("other!"), 6)
	if r := e.tusPatch(loc, 0, []byte("victim")); r.StatusCode/100 == 2 {
		t.Fatal("mismatch accepted")
	}
	if !e.bl.Has(sha("victim")) {
		t.Fatal("existing blob deleted by mismatched upload")
	}
	if r := e.do("GET", "/"+m.Slug+"/raw", "", nil); r.StatusCode != 200 || readBody(r) != "victim" {
		t.Fatal(r.Status)
	}
}

// Critical 2: tus upload ids must not escape the uploads dir.
func TestTusRejectsTraversalIDs(t *testing.T) {
	e := newTestServer(t)
	outside := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(outside+".info", []byte(`{"ID":"victim","Size":5,"Offset":0}`), 0o600)
	os.WriteFile(outside+".lock", []byte("999999"), 0o600)
	rel, _ := filepath.Rel(filepath.Join(e.dataDir, "uploads"), outside)
	esc := strings.ReplaceAll(url.PathEscape(rel), "/", "%2F")
	for _, p := range []string{"/v1/uploads/" + esc, "/v1/uploads/..%2F..%2Fetc%2Fpasswd", "/v1/uploads/ABC", "/v1/uploads/a/b"} {
		r := e.do("HEAD", p, e.token, nil, "Tus-Resumable", "1.0.0")
		if r.StatusCode != 404 {
			t.Errorf("%s: %s", p, r.Status)
		}
	}
	if _, err := os.Stat(outside + ".lock"); err != nil {
		t.Fatal("lock file outside data dir was removed")
	}
}

// Critical 3: no Range trick reads a view-limited share without consuming a view.
func TestRangeCannotBypassViewLimit(t *testing.T) {
	e := newTestServer(t)
	one := 1
	rq := req(share.KindText, "a.txt", "text/plain")
	rq.MaxViews = &one
	m := e.publish(rq, "secret body").Manifest
	got := 0
	for _, rg := range []string{"bytes=1-,0-0", "bytes= 0-", "bytes=00-", "bytes=5-"} {
		if r := e.do("GET", "/"+m.Slug+"/raw", "", nil, "Range", rg); r.StatusCode/100 == 2 {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("%d reads succeeded on a once share", got)
	}
}

// Important 4a: a ticketed raw redirect must reuse the original ticket, not mint a fresh one.
func TestTicketNotRenewedOnRedirect(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindHTML, "r.html", "text/html"), "<p>x</p>").Manifest
	u := assetURL(t, readBody(e.do("GET", "/"+m.Slug, "", nil)))
	tk := u.Query().Get("t")
	e.now = e.now.Add(5 * time.Hour)
	r := e.do("GET", "/"+m.Slug+"/raw/r.html?t="+url.QueryEscape(tk), "", nil)
	if r.StatusCode != 302 || !strings.Contains(r.Header.Get("Location"), "t="+url.QueryEscape(tk)) {
		t.Fatal(r.Status, r.Header.Get("Location"))
	}
}

// Important 4b: the content host enforces expiry.
func TestContentHostRespectsExpiry(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindHTML, "r.html", "text/html"), "<p>x</p>").Manifest
	u := assetURL(t, readBody(e.do("GET", "/"+m.Slug, "", nil)))
	e.do("POST", "/v1/shares/"+m.Slug+"/expire", e.token, nil)
	if code, _, h := e.content(u); code != 410 || h["Content-Security-Policy"] != sandboxCSP {
		t.Fatal("expired content served:", code)
	}
}

// Important 5: XML-family and malformed MIME types never render as documents on the main host.
func TestActiveXMLTypesRedirect(t *testing.T) {
	e := newTestServer(t)
	for _, mt := range []string{"application/rss+xml", "application/xslt+xml", "application/vnd.mozilla.xul+xml", "text/html,", "TEXT/HTML"} {
		m := e.publish(req(share.KindFile, "f.bin", mt), "<x:script xmlns:x='http://www.w3.org/1999/xhtml'>1</x:script>").Manifest
		r := e.do("GET", "/"+m.Slug+"/raw", "", nil)
		if r.StatusCode != 302 && r.Header.Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%s served as a document on main host: %s %s", mt, r.Status, r.Header.Get("Content-Type"))
		}
	}
}

func TestMainHostRawHasSandboxCSP(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindImage, "a.png", "image/png"), "PNG").Manifest
	r := e.do("GET", "/"+m.Slug+"/raw", "", nil)
	if !strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal(r.Header.Get("Content-Security-Policy"))
	}
}

// Important 6: HEAD requests and link-preview bots don't burn view-limited shares.
func TestHeadAndUnfurlersDontConsume(t *testing.T) {
	e := newTestServer(t)
	one := 1
	rq := req(share.KindImage, "a.png", "image/png")
	rq.MaxViews = &one
	m := e.publish(rq, "PNG").Manifest
	e.do("HEAD", "/"+m.Slug, "", nil)
	e.do("HEAD", "/"+m.Slug+"/raw", "", nil)
	for _, ua := range []string{"Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)", "facebookexternalhit/1.1", "WhatsApp/2.23", "Twitterbot/1.0", "TelegramBot (like TwitterBot)", "Mozilla/5.0 (compatible; Discordbot/2.0)"} {
		r := e.do("GET", "/"+m.Slug, "", nil, "User-Agent", ua)
		if body := readBody(r); r.StatusCode != 200 || strings.Contains(body, "/raw/") {
			t.Fatalf("%s: %s", ua, r.Status)
		}
	}
	if r := e.do("GET", "/"+m.Slug, "", nil, "User-Agent", "Mozilla/5.0 Safari"); r.StatusCode != 200 {
		t.Fatal("real recipient got", r.Status)
	}
}
