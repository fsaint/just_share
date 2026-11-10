package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
)

func TestCleanPath(t *testing.T) {
	good := map[string]string{"a/b.html": "a/b.html", "./x.md": "x.md", "my report.html": "my report.html", "résumé.md": "résumé.md", `dir\file.txt`: "dir/file.txt"}
	for in, want := range good {
		got, err := CleanPath(in)
		if err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	long := make([]byte, 256)
	for i := range long {
		long[i] = 'a'
	}
	for _, bad := range []string{"../x", "a/../../x", "/etc/passwd", "", ".", "a\x00b", string(long), "C:/x"} {
		if got, err := CleanPath(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func sampleShare() store.Share {
	return store.Share{ID: 1, Slug: "k7Qz2mPa", Kind: share.KindHTML, Title: "Q3", CurrentVersion: 3, CreatedAt: time.Now()}
}

func TestManifestJSONShape(t *testing.T) {
	m := BuildManifest("http://localhost:8790", sampleShare(), []store.File{{Path: "my report.html", MIME: "text/html", SHA256: "ab", Size: 10}}, time.Now())
	b, _ := json.Marshal(m)
	var got map[string]any
	json.Unmarshal(b, &got)
	for _, k := range []string{"slug", "url", "kind", "title", "version", "created_at", "expires_at", "status", "owner", "files", "text_url", "media", "view_count"} {
		if _, ok := got[k]; !ok {
			t.Errorf("missing %s in %s", k, b)
		}
	}
	if got["expires_at"] != nil {
		t.Error("expires_at should be null")
	}
	if got["url"] != "http://localhost:8790/k7Qz2mPa" || got["text_url"] != "http://localhost:8790/k7Qz2mPa.md" || got["status"] != "active" {
		t.Error(string(b))
	}
	f := got["files"].([]any)[0].(map[string]any)
	if f["raw_url"] != "http://localhost:8790/k7Qz2mPa/raw/my%20report.html" {
		t.Error(f["raw_url"])
	}
}

func TestManifestExpiredStatus(t *testing.T) {
	s := sampleShare()
	now := time.Now()
	s.ExpiredAt = &now
	if m := BuildManifest("http://x", s, nil, now); m.Status != "expired" {
		t.Fatal(m.Status)
	}
}
