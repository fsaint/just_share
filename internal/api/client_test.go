package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/server"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
)

type env struct {
	ts    *httptest.Server
	bl    *blob.Store
	token string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "js.db"))
	t.Cleanup(func() { st.Close() })
	bl, _ := blob.New(filepath.Join(dir, "blobs"))
	var h http.Handler
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)
	h, _ = server.New(server.Config{Base: ts.URL, ContentBase: "http://content.test", DataDir: dir}, st, bl)
	tok, _, _ := st.CreateToken(context.Background(), 1, "t", []string{"shares:read", "shares:write"})
	return &env{ts: ts, bl: bl, token: tok}
}

func (e *env) client(t *testing.T) *api.Client {
	c := api.NewClient(e.ts.URL, e.token)
	c.CacheDir = t.TempDir()
	c.RetryDelay = time.Millisecond
	return c
}

func memFile(path, content string) api.LocalFile {
	return api.LocalFile{Path: path, Size: int64(len(content)), Open: func() (io.ReadSeekCloser, error) {
		return nopCloser{strings.NewReader(content)}, nil
	}}
}

type nopCloser struct{ io.ReadSeeker }

func (nopCloser) Close() error { return nil }

func shaOf(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func TestClientPutAndManifest(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	var events []api.ProgressEvent
	fr, err := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("r.md", "# hello")}, Progress: func(ev api.ProgressEvent) { events = append(events, ev) }})
	if err != nil {
		t.Fatal(err)
	}
	m, err := api.NewClient(e.ts.URL, "").Manifest(context.Background(), fr.URL)
	if err != nil || m.Kind != share.KindMarkdown || m.Version != 1 || m.Title != "r.md" {
		t.Fatal(m, err)
	}
	var phases []string
	for _, ev := range events {
		phases = append(phases, ev.Phase)
	}
	got := strings.Join(phases, ",")
	if !strings.HasPrefix(got, "hash,created,upload") || !strings.HasSuffix(got, "finalize,done") {
		t.Fatal(got)
	}
	if events[1].URL != fr.URL || events[1].Slug == "" {
		t.Fatal("created event lacks url", events[1])
	}
}

func TestClientUpdateKeepsSlug(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	a, _ := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("r.md", "v1")}})
	b, err := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("r.md", "v2")}, Update: a.Manifest.Slug})
	if err != nil || b.URL != a.URL || b.Manifest.Version != 2 {
		t.Fatal(b, err)
	}
}

// flakyTransport fails the first PATCH with a network error and counts bytes in successful PATCHes.
type flakyTransport struct {
	mu        sync.Mutex
	failFirst bool
	patched   int64
	heads     int
}

func (f *flakyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	if r.Method == "HEAD" {
		f.heads++
	}
	if r.Method == "PATCH" && f.failFirst {
		f.failFirst = false
		f.mu.Unlock()
		return nil, errors.New("simulated network drop")
	}
	f.mu.Unlock()
	var n int64
	if r.Method == "PATCH" && r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		n = int64(len(b))
		r.Body = io.NopCloser(bytes.NewReader(b))
	}
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && r.Method == "PATCH" && resp.StatusCode == 204 {
		f.mu.Lock()
		f.patched += n
		f.mu.Unlock()
	}
	return resp, err
}

func TestClientResumeAfterDrop(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	ft := &flakyTransport{failFirst: true}
	c.HTTP = &http.Client{Transport: ft}
	content := strings.Repeat("x", 100)
	if _, err := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("a.txt", content)}}); err != nil {
		t.Fatal(err)
	}
	if !e.bl.Has(shaOf(content)) || ft.heads == 0 {
		t.Fatal("not resumed via HEAD", ft.heads)
	}
}

func TestClientResumesFromCache(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.ChunkSize = 4
	ft := &flakyTransport{}
	c.HTTP = &http.Client{Transport: ft}
	content := "0123456789abcdefghij"
	ctx, cancel := context.WithCancel(context.Background())
	_, err := c.Put(ctx, api.PutOptions{Files: []api.LocalFile{memFile("a.txt", content)}, Progress: func(ev api.ProgressEvent) {
		if ev.Phase == "upload" && ev.Bytes >= 4 {
			cancel()
		}
	}})
	if err == nil {
		t.Fatal("expected cancellation")
	}
	first := ft.patched
	if first == 0 || first >= int64(len(content)) {
		t.Fatal("first run sent", first)
	}
	headsBefore := ft.heads
	if _, err := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("a.txt", content)}}); err != nil {
		t.Fatal(err)
	}
	if ft.patched != int64(len(content)) {
		t.Fatalf("re-sent bytes: total patched %d for %d", ft.patched, len(content))
	}
	if ft.heads == headsBefore {
		t.Fatal("cached upload not HEADed")
	}
	entries, _ := os.ReadFile(filepath.Join(c.CacheDir, "uploads.json"))
	if strings.Contains(string(entries), shaOf(content)) {
		t.Fatal("cache entry not removed")
	}
}

func TestManifestFromURLOrSlug(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	fr, _ := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("n.md", "# x")}})
	pub := api.NewClient(e.ts.URL, "")
	for _, ref := range []string{fr.URL, fr.Manifest.Slug} {
		if m, err := pub.Manifest(context.Background(), ref); err != nil || m.Slug != fr.Manifest.Slug {
			t.Fatal(ref, m, err)
		}
	}
	if _, err := pub.Manifest(context.Background(), "zzzzzzzz"); !errors.Is(err, api.ErrNotFound) {
		t.Fatal(err)
	}
	c.Expire(context.Background(), fr.Manifest.Slug)
	if _, err := pub.Manifest(context.Background(), fr.URL); !errors.Is(err, api.ErrExpired) {
		t.Fatal(err)
	}
}

func TestClientRawFollowsToText(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	fr, _ := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("n.md", "# body")}})
	rc, mime, err := api.NewClient(e.ts.URL, "").Raw(context.Background(), fr.Manifest.Files[0].RawURL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "# body" || mime != "text/markdown" {
		t.Fatal(string(b), mime)
	}
}

func TestClientListExpireRevive(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	fr, _ := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("n.md", "# x")}, TTL: "1h", Title: "T"})
	if fr.Manifest.ExpiresAt == nil || fr.Manifest.Title != "T" {
		t.Fatal(fr.Manifest)
	}
	list, err := c.List(context.Background(), api.ListOptions{Status: "active"})
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if m, _ := c.Expire(context.Background(), fr.Manifest.Slug); m.Status != "expired" {
		t.Fatal(m.Status)
	}
	if m, _ := c.Revive(context.Background(), fr.Manifest.Slug); m.Status != "active" {
		t.Fatal(m.Status)
	}
	if err := c.Delete(context.Background(), fr.Manifest.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(context.Background(), fr.Manifest.Slug); !errors.Is(err, api.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestClientAuthError(t *testing.T) {
	e := newEnv(t)
	c := api.NewClient(e.ts.URL, "js_wrong")
	_, err := c.Put(context.Background(), api.PutOptions{Files: []api.LocalFile{memFile("a.txt", "x")}})
	if err == nil || !strings.Contains(err.Error(), "invalid token") {
		t.Fatal(err)
	}
}
