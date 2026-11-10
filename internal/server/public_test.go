package server

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/share"
)

func req(kind share.Kind, path, mime string) api.CreateShareRequest {
	return api.CreateShareRequest{Kind: kind, Files: []api.FileSpec{{Path: path, MIME: mime}}}
}

var srcRe = regexp.MustCompile(`src="([^"]+)"`)

// assetURL pulls the first src="" out of a viewer page.
func assetURL(t *testing.T, body string) *url.URL {
	t.Helper()
	m := srcRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no src in %s", body)
	}
	u, err := url.Parse(strings.ReplaceAll(m[1], "&amp;", "&"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *testEnv) content(u *url.URL, hdr ...string) (int, string, map[string]string) {
	e.t.Helper()
	r := e.do("GET", u.RequestURI(), "", nil, append([]string{"Host", u.Host}, hdr...)...)
	h := map[string]string{}
	for k := range r.Header {
		h[k] = r.Header.Get(k)
	}
	return r.StatusCode, readBody(r), h
}

const sandboxCSP = "sandbox allow-scripts allow-popups allow-forms"

func TestViewerHTMLUsesIframe(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindHTML, "r.html", "text/html"), "<h1>SECRET-HTML</h1>").Manifest
	body := readBody(e.do("GET", "/"+m.Slug, "", nil))
	if !strings.Contains(body, `<iframe sandbox="allow-scripts allow-popups allow-forms"`) || !strings.Contains(body, `src="http://`+contentHost+`/`) {
		t.Fatal(body)
	}
	if strings.Contains(body, "SECRET-HTML") {
		t.Fatal("user HTML inlined on main host")
	}
	code, got, h := e.content(assetURL(t, body))
	if code != 200 || got != "<h1>SECRET-HTML</h1>" || h["Content-Security-Policy"] != sandboxCSP {
		t.Fatal(code, got, h)
	}
}

func TestRawHTMLRedirectsToContentHost(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindHTML, "r.html", "text/html"), "<p>x</p>").Manifest
	r := e.do("GET", "/"+m.Slug+"/raw", "", nil)
	if r.StatusCode != 302 || !strings.HasPrefix(r.Header.Get("Location"), "http://"+contentHost+"/") {
		t.Fatal(r.Status, r.Header.Get("Location"))
	}
	svg := e.publish(req(share.KindImage, "a.svg", "image/svg+xml"), "<svg onload='alert(1)'/>").Manifest
	if r := e.do("GET", "/"+svg.Slug+"/raw/a.svg", "", nil); r.StatusCode != 302 {
		t.Fatal("svg served on main host:", r.Status)
	}
}

func TestContentHostCSP(t *testing.T) {
	e := newTestServer(t)
	for _, p := range []string{"/nope/1/x.html", "/", "/v1/shares"} {
		r := e.do("GET", p, "", nil, "Host", contentHost)
		if r.StatusCode != 404 || r.Header.Get("Content-Security-Policy") != sandboxCSP || r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal(p, r.Status, r.Header)
		}
	}
}

func TestContentHostRequiresTicket(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindHTML, "r.html", "text/html"), "<p>x</p>").Manifest
	u := &url.URL{Host: contentHost, Path: "/" + m.Slug + "/1/r.html"}
	if code, _, _ := e.content(u); code != 403 {
		t.Fatal("served without ticket:", code)
	}
	u.RawQuery = "t=forged"
	if code, _, _ := e.content(u); code != 403 {
		t.Fatal("served with forged ticket:", code)
	}
}

func TestTicketExpires(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindHTML, "r.html", "text/html"), "<p>x</p>").Manifest
	u := assetURL(t, readBody(e.do("GET", "/"+m.Slug, "", nil)))
	e.now = e.now.Add(7 * time.Hour)
	if code, _, _ := e.content(u); code != 403 {
		t.Fatal("stale ticket accepted:", code)
	}
}

func TestPDFInlineViewer(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindDocument, "c.pdf", "application/pdf"), "%PDF-1.4 fake").Manifest
	body := readBody(e.do("GET", "/"+m.Slug, "", nil))
	if !strings.Contains(body, `<iframe src="http://`+contentHost+`/`) || strings.Contains(body, "<iframe sandbox") {
		t.Fatal(body)
	}
	code, _, h := e.content(assetURL(t, body))
	if code != 200 || h["Content-Type"] != "application/pdf" || h["Content-Security-Policy"] == sandboxCSP {
		t.Fatal(code, h)
	}
	// A fake .pdf that isn't a PDF stays sandboxed.
	fake := e.publish(req(share.KindDocument, "x.pdf", "application/pdf"), "<script>alert(1)</script>").Manifest
	code, _, h = e.content(assetURL(t, readBody(e.do("GET", "/"+fake.Slug, "", nil))))
	if h["Content-Security-Policy"] != sandboxCSP || h["Content-Type"] == "application/pdf" {
		t.Fatal("fake pdf not sandboxed", code, h)
	}
}

func TestDocxDownloadPage(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindDocument, "plan.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"), "PK fake docx").Manifest
	body := readBody(e.do("GET", "/"+m.Slug, "", nil))
	if !strings.Contains(body, "plan.docx") || !strings.Contains(body, "download") {
		t.Fatal(body)
	}
}

func TestMarkdownViewerSanitized(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindMarkdown, "n.md", "text/markdown"), "# Title\n\n<script>alert('pwn')</script>").Manifest
	body := readBody(e.do("GET", "/"+m.Slug, "", nil))
	if !strings.Contains(body, "<h1") || strings.Contains(body, "alert('pwn')") {
		t.Fatal(body)
	}
}

func TestTextViewerEscaped(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindText, "a.txt", "text/plain"), "<b>not bold</b>").Manifest
	body := readBody(e.do("GET", "/"+m.Slug, "", nil))
	if !strings.Contains(body, "&lt;b&gt;not bold") {
		t.Fatal(body)
	}
}

func TestVideoRange(t *testing.T) {
	e := newTestServer(t)
	content := "0123456789"
	m := e.publish(req(share.KindVideo, "v.mp4", "video/mp4"), content).Manifest
	body := readBody(e.do("GET", "/"+m.Slug, "", nil))
	if !strings.Contains(body, "<video") || !strings.Contains(body, "playsinline") {
		t.Fatal(body)
	}
	u := assetURL(t, body)
	r := e.do("GET", u.RequestURI(), "", nil, "Range", "bytes=0-1")
	if r.StatusCode != 206 || r.Header.Get("Content-Range") != "bytes 0-1/10" || readBody(r) != "01" {
		t.Fatal(r.Status, r.Header.Get("Content-Range"))
	}
	h := e.do("HEAD", u.RequestURI(), "", nil)
	if h.StatusCode != 200 || h.Header.Get("Content-Length") != "10" || h.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatal(h.Status, h.Header)
	}
}

func TestOnceViaViewer(t *testing.T) {
	e := newTestServer(t)
	one := 1
	rq := req(share.KindImage, "a.png", "image/png")
	rq.MaxViews = &one
	m := e.publish(rq, "PNGDATA").Manifest
	r := e.do("GET", "/"+m.Slug, "", nil)
	body := readBody(r)
	if r.StatusCode != 200 {
		t.Fatal(r.Status)
	}
	// The single view still loads its image (ticketed asset), several times.
	u := assetURL(t, body)
	for i := 0; i < 3; i++ {
		if a := e.do("GET", u.RequestURI(), "", nil); a.StatusCode != 200 || readBody(a) != "PNGDATA" {
			t.Fatal("asset of a once-share failed:", a.Status)
		}
	}
	if r := e.do("GET", "/"+m.Slug, "", nil); r.StatusCode != 410 {
		t.Fatal("second view:", r.Status)
	}
	if r := e.do("GET", "/"+m.Slug+"/raw", "", nil); r.StatusCode != 410 {
		t.Fatal("raw after once:", r.Status)
	}
}

func TestRawWithoutTicketCountsView(t *testing.T) {
	e := newTestServer(t)
	one := 1
	rq := req(share.KindText, "a.txt", "text/plain")
	rq.MaxViews = &one
	m := e.publish(rq, "hello").Manifest
	r := e.do("GET", "/"+m.Slug+"/raw", "", nil, "User-Agent", "curl/8")
	if r.StatusCode != 200 || readBody(r) != "hello" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(r.Status)
	}
	if r := e.do("GET", "/"+m.Slug+"/raw", "", nil); r.StatusCode != 410 {
		t.Fatal(r.Status)
	}
}

func TestManifestDoesNotConsumeView(t *testing.T) {
	e := newTestServer(t)
	one := 1
	rq := req(share.KindMarkdown, "n.md", "text/markdown")
	rq.MaxViews = &one
	m := e.publish(rq, "# x").Manifest
	for i := 0; i < 3; i++ {
		if r := e.do("GET", "/"+m.Slug+".json", "", nil); r.StatusCode != 200 {
			t.Fatal(r.Status)
		}
	}
	if r := e.do("GET", "/"+m.Slug, "", nil); r.StatusCode != 200 {
		t.Fatal(r.Status)
	}
}

func TestAcceptJSONOnSlug(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindMarkdown, "n.md", "text/markdown"), "# x").Manifest
	r := e.do("GET", "/"+m.Slug, "", nil, "Accept", "application/json")
	if r.Header.Get("Content-Type") != "application/json" {
		t.Fatal(r.Header)
	}
	got := decode[api.Manifest](t, r)
	if got.Kind != share.KindMarkdown || got.Files[0].RawURL != e.ts.URL+"/"+m.Slug+"/raw/n.md" {
		t.Fatal(got)
	}
	html := e.do("GET", "/"+m.Slug, "", nil)
	if !strings.Contains(html.Header.Get("Link"), `</`+m.Slug+`.json>; rel="alternate"`) || !strings.Contains(readBody(html), `type="application/json"`) {
		t.Fatal("no alternate link")
	}
}

func TestExpiredManifest410(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindMarkdown, "n.md", "text/markdown"), "# x").Manifest
	e.do("POST", "/v1/shares/"+m.Slug+"/expire", e.token, nil)
	r := e.do("GET", "/"+m.Slug+".json", "", nil)
	if r.StatusCode != 410 || strings.TrimSpace(readBody(r)) != `{"status":"expired"}` {
		t.Fatal(r.Status)
	}
	v := e.do("GET", "/"+m.Slug, "", nil)
	if v.StatusCode != 410 || !strings.Contains(readBody(v), "no longer available") {
		t.Fatal(v.Status)
	}
}

func TestUnknownSlug404(t *testing.T) {
	e := newTestServer(t)
	for _, p := range []string{"/zzzzzzzz", "/zzzzzzzz.json", "/zzzzzzzz/raw"} {
		if r := e.do("GET", p, "", nil); r.StatusCode != 404 {
			t.Fatal(p, r.Status)
		}
	}
}

func TestUploadingPage(t *testing.T) {
	e := newTestServer(t)
	rq := req(share.KindMarkdown, "n.md", "text/markdown")
	rq.Files[0].SHA256, rq.Files[0].Size = sha("# later"), 7
	cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares", e.token, rq))
	for i := 0; i < 3; i++ {
		r := e.do("GET", "/"+cr.Slug, "", nil)
		body := readBody(r)
		if r.StatusCode != 200 || !strings.Contains(body, "Uploading") || !strings.Contains(body, `http-equiv="refresh"`) {
			t.Fatal(r.Status, body)
		}
	}
	j := e.do("GET", "/"+cr.Slug+".json", "", nil)
	if j.StatusCode != 202 || strings.TrimSpace(readBody(j)) != `{"status":"uploading"}` {
		t.Fatal(j.Status)
	}
	if r := e.do("GET", "/"+cr.Slug+"/raw", "", nil); r.StatusCode != 404 {
		t.Fatal(r.Status)
	}
	loc := e.tusCreate(sha("# later"), 7)
	e.tusPatch(loc, 0, []byte("# later"))
	e.do("POST", "/v1/shares/"+cr.Slug+"/finalize", e.token, nil)
	if body := readBody(e.do("GET", "/"+cr.Slug, "", nil)); !strings.Contains(body, "<h1") {
		t.Fatal(body)
	}
	if m := decode[api.Manifest](t, e.do("GET", "/"+cr.Slug+".json", "", nil)); m.ViewCount != 1 {
		t.Fatal("view count", m.ViewCount)
	}
}
