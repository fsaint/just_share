package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/server"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
)

func testServer(t *testing.T) string {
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
	t.Setenv("JS_TOKEN", tok)
	t.Setenv("JS_SERVER", ts.URL)
	t.Setenv("JS_CACHE_DIR", t.TempDir())
	t.Setenv("JS_CONFIG_DIR", t.TempDir())
	return ts.URL
}

func run(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	var out, errb bytes.Buffer
	cmd := NewRoot(strings.NewReader(stdin), &out, &errb)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), errb.String(), err
}

func writeTemp(t *testing.T, name, content string) string {
	p := filepath.Join(t.TempDir(), name)
	os.WriteFile(p, []byte(content), 0o644)
	return p
}

func TestCLIPutJSON(t *testing.T) {
	base := testServer(t)
	out, errs, err := run(t, "", "put", writeTemp(t, "r.html", "<h1>x</h1>"), "--json", "--no-copy")
	if err != nil {
		t.Fatal(err, errs)
	}
	var fr api.FinalizeResponse
	if err := json.Unmarshal([]byte(out), &fr); err != nil || !strings.HasPrefix(fr.URL, base+"/") || fr.Manifest.Kind != share.KindHTML {
		t.Fatal(out, err)
	}
}

func TestCLIDefaultIsPut(t *testing.T) {
	testServer(t)
	out, errs, err := run(t, "", writeTemp(t, "n.md", "# hi"), "--no-copy")
	if err != nil || !strings.HasPrefix(out, "✓ http") {
		t.Fatal(out, errs, err)
	}
}

func TestCLIProgressNDJSON(t *testing.T) {
	testServer(t)
	out, _, err := run(t, "", "put", writeTemp(t, "a.png", "PNG"), "--progress=ndjson", "--no-copy")
	if err != nil {
		t.Fatal(err)
	}
	var created, firstUpload, last = -1, -1, api.ProgressEvent{}
	sc := bufio.NewScanner(strings.NewReader(out))
	i := 0
	var createdURL string
	for sc.Scan() {
		var ev api.ProgressEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("line %d not JSON: %s", i, sc.Text())
		}
		if ev.Phase == "created" && created < 0 {
			created, createdURL = i, ev.URL
		}
		if ev.Phase == "upload" && firstUpload < 0 {
			firstUpload = i
		}
		last = ev
		i++
	}
	if created < 0 || createdURL == "" || created > firstUpload || last.Phase != "done" || last.URL != createdURL {
		t.Fatal(out)
	}
}

func TestCLIStdinMarkdown(t *testing.T) {
	testServer(t)
	out, _, err := run(t, "# hi\n", "put", "-", "--md", "--json", "--no-copy")
	if err != nil {
		t.Fatal(err)
	}
	var fr api.FinalizeResponse
	json.Unmarshal([]byte(out), &fr)
	if fr.Manifest.Kind != share.KindMarkdown {
		t.Fatal(out)
	}
}

func TestCLIOnceSetsViews(t *testing.T) {
	testServer(t)
	out, _, _ := run(t, "", "put", writeTemp(t, "a.txt", "x"), "--once", "--json", "--no-copy")
	var fr api.FinalizeResponse
	json.Unmarshal([]byte(out), &fr)
	if fr.Manifest.MaxViews == nil || *fr.Manifest.MaxViews != 1 {
		t.Fatal(out)
	}
}

func TestCLILsExpireReviveRm(t *testing.T) {
	testServer(t)
	out, _, _ := run(t, "", "put", writeTemp(t, "a.txt", "x"), "--json", "--no-copy", "--title", "Alpha")
	var fr api.FinalizeResponse
	json.Unmarshal([]byte(out), &fr)
	slug := fr.Manifest.Slug
	ls, _, err := run(t, "", "ls")
	if err != nil || !strings.Contains(ls, slug) || !strings.Contains(ls, "Alpha") {
		t.Fatal(ls, err)
	}
	if out, _, err := run(t, "", "expire", slug, "--json"); err != nil || !strings.Contains(out, `"status":"expired"`) {
		t.Fatal(out, err)
	}
	if out, _, err := run(t, "", "revive", fr.URL, "--json"); err != nil || !strings.Contains(out, `"status":"active"`) {
		t.Fatal(out, err)
	}
	if _, _, err := run(t, "", "rm", slug); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, "", "info", slug); err == nil {
		t.Fatal("info after rm succeeded")
	}
}

func TestCLIReadWithoutToken(t *testing.T) {
	testServer(t)
	out, _, _ := run(t, "", "put", writeTemp(t, "n.md", "# public text"), "--json", "--no-copy")
	var fr api.FinalizeResponse
	json.Unmarshal([]byte(out), &fr)
	t.Setenv("JS_TOKEN", "")
	got, _, err := run(t, "", "read", fr.URL, "--text")
	if err != nil || !strings.Contains(got, "# public text") {
		t.Fatal(got, err)
	}
}

func TestCLIMissingToken(t *testing.T) {
	testServer(t)
	t.Setenv("JS_TOKEN", "")
	t.Setenv("JS_NO_KEYCHAIN", "1")
	_, _, err := run(t, "", "put", writeTemp(t, "a.txt", "x"), "--no-copy")
	if err == nil || !strings.Contains(err.Error(), "js token set") {
		t.Fatal(err)
	}
}

func TestLooksLikeMarkdown(t *testing.T) {
	for s, want := range map[string]bool{
		"# Title\nbody": true, "- item\n- item": true, "1. one\n2. two": true, "```go\nx\n```": true,
		"just a sentence": false, "#hashtag": false, "": false, "price: $5 - $6": false,
	} {
		if LooksLikeMarkdown(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}
