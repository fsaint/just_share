package server

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/share"
)

func testPNG(w, h int) string {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return b.String()
}

func (e *testEnv) imageShare(mod func(*api.CreateShareRequest)) api.Manifest {
	r := req(share.KindImage, "pic.png", "image/png")
	if mod != nil {
		mod(&r)
	}
	return e.publish(r, testPNG(64, 48)).Manifest
}

func TestViewerHasOGTags(t *testing.T) {
	e := newTestServer(t)
	m := e.imageShare(nil)
	body := readBody(e.do("GET", "/"+m.Slug, "", nil, "User-Agent", "Mozilla/5.0"))
	for _, want := range []string{
		`property="og:image" content="` + e.ts.URL + "/" + m.Slug + `/thumb.jpg"`,
		`name="twitter:card" content="summary_large_image"`,
		`property="og:url" content="` + e.ts.URL + "/" + m.Slug + `"`,
		`property="og:description" content="Image · `,
		`property="og:type" content="website"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, "/raw/") && strings.Contains(body, `og:image" content="`+e.ts.URL+"/"+m.Slug+"/raw") {
		t.Error("og:image still points at the ticketed raw URL")
	}
}

func TestThumbServedWithoutConsumingView(t *testing.T) {
	e := newTestServer(t)
	m := e.imageShare(nil)
	for i := 0; i < 2; i++ {
		r := e.do("GET", "/"+m.Slug+"/thumb.jpg", "", nil)
		readBody(r)
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("thumb: %s %s", r.Status, r.Header.Get("Content-Type"))
		}
	}
	got := decode[api.Manifest](t, e.do("GET", "/v1/shares/"+m.Slug, e.token, nil))
	if got.ViewCount != 0 {
		t.Fatalf("view_count = %d, want 0", got.ViewCount)
	}
}

func TestThumbNotServedForLimitedShare(t *testing.T) {
	e := newTestServer(t)
	three := 3
	m := e.imageShare(func(r *api.CreateShareRequest) { r.MaxViews = &three })
	if r := e.do("GET", "/"+m.Slug+"/thumb.jpg", "", nil); r.StatusCode != 404 {
		t.Fatalf("thumb of limited share: %s", r.Status)
	}
	for _, ua := range []string{"Slackbot-LinkExpanding 1.0", "Mozilla/5.0"} {
		body := readBody(e.do("GET", "/"+m.Slug, "", nil, "User-Agent", ua))
		if strings.Contains(body, "og:image") {
			t.Fatalf("%s: limited share exposes og:image", ua)
		}
	}
}

func TestThumbGoneAfterExpire(t *testing.T) {
	e := newTestServer(t)
	m := e.imageShare(nil)
	readBody(e.do("POST", "/v1/shares/"+m.Slug+"/expire", e.token, nil))
	if r := e.do("GET", "/"+m.Slug+"/thumb.jpg", "", nil); r.StatusCode != 404 {
		t.Fatalf("thumb after expire: %s", r.Status)
	}
}

func TestManifestThumbnailURL(t *testing.T) {
	e := newTestServer(t)
	m := e.imageShare(nil)
	got := decode[api.Manifest](t, e.do("GET", "/"+m.Slug+".json", "", nil))
	if got.Media.ThumbnailURL == nil || *got.Media.ThumbnailURL != e.ts.URL+"/"+m.Slug+"/thumb.jpg" {
		t.Fatalf("thumbnail_url = %v", got.Media.ThumbnailURL)
	}
	pdf := e.publish(req(share.KindDocument, "a.pdf", "application/pdf"), "%PDF-1.4").Manifest
	got = decode[api.Manifest](t, e.do("GET", "/"+pdf.Slug+".json", "", nil))
	if got.Media.ThumbnailURL != nil {
		t.Fatal("PDF has a thumbnail_url")
	}
}

func TestNonImageOGHasNoImage(t *testing.T) {
	e := newTestServer(t)
	pdf := e.publish(req(share.KindDocument, "a.pdf", "application/pdf"), "%PDF-1.4").Manifest
	body := readBody(e.do("GET", "/"+pdf.Slug, "", nil, "User-Agent", "Mozilla/5.0"))
	if !strings.Contains(body, `og:description" content="PDF · `) {
		t.Error("missing PDF description")
	}
	if strings.Contains(body, "og:image") {
		t.Error("PDF page has og:image")
	}
	if !strings.Contains(body, `name="twitter:card" content="summary"`) {
		t.Error("want twitter:card summary")
	}
}

func TestPurgeRemovesThumbnails(t *testing.T) {
	e := newTestServer(t)
	m := e.imageShare(nil)
	readBody(e.do("GET", "/"+m.Slug+"/thumb.jpg", "", nil))
	thumbs, _ := filepath.Glob(filepath.Join(e.dataDir, "thumbs", "*"))
	if len(thumbs) != 1 {
		t.Fatalf("thumbs on disk: %v", thumbs)
	}
	readBody(e.do("DELETE", "/v1/shares/"+m.Slug, e.token, nil))
	if _, err := Purge(context.Background(), e.st, e.bl, e.now.Add(PurgeGrace+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(thumbs[0]); !os.IsNotExist(err) {
		t.Fatal("thumbnail survived purge")
	}
}

func TestThumbNotCacheableAtEdge(t *testing.T) {
	e := newTestServer(t)
	m := e.imageShare(nil)
	r := e.do("GET", "/"+m.Slug+"/thumb.jpg", "", nil)
	readBody(r)
	if cc := r.Header.Get("Cache-Control"); !strings.Contains(cc, "private") || strings.Contains(cc, "public") {
		t.Fatalf("Cache-Control = %q: Cloudflare would serve it after delete/expiry", cc)
	}
}

func TestThumbFailureIsCached(t *testing.T) {
	e := newTestServer(t)
	m := e.publish(req(share.KindImage, "broken.png", "image/png"), "\x89PNG\r\n\x1a\nnot really").Manifest
	for i := 0; i < 2; i++ {
		if r := e.do("GET", "/"+m.Slug+"/thumb.jpg", "", nil); r.StatusCode != 404 {
			t.Fatalf("broken image thumb: %s", r.Status)
		}
	}
	fails, _ := filepath.Glob(filepath.Join(e.dataDir, "thumbs", "*.fail"))
	if len(fails) != 1 {
		t.Fatalf("failure markers: %v", fails)
	}
}

func TestThumbDecodesOneAtATime(t *testing.T) {
	e := newTestServer(t)
	var slugs []string
	for i := 0; i < 6; i++ {
		r := req(share.KindImage, "p.png", "image/png")
		slugs = append(slugs, e.publish(r, testPNG(900+i, 700)).Manifest.Slug)
	}
	thumbMaxInFlight.Store(0)
	var wg sync.WaitGroup
	for _, s := range slugs {
		wg.Add(1)
		go func() { defer wg.Done(); readBody(e.do("GET", "/"+s+"/thumb.jpg", "", nil)) }()
	}
	wg.Wait()
	if got := thumbMaxInFlight.Load(); got != 1 {
		t.Fatalf("max concurrent decodes = %d, want 1", got)
	}
}
