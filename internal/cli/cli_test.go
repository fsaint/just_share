package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/exifgps"
	"github.com/fsaint/justshare/internal/exifgps/exiftest"
	"github.com/fsaint/justshare/internal/server"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
	"github.com/zalando/go-keyring"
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

func TestPutStripsGPS(t *testing.T) {
	testServer(t)
	orig := exiftest.JPEG(exiftest.TIFF(binary.LittleEndian, true))
	p := filepath.Join(t.TempDir(), "photo.jpg")
	os.WriteFile(p, orig, 0o644)
	stripped, changed := exifgps.Strip(orig)
	if !changed {
		t.Fatal("fixture has no GPS")
	}
	shaOf := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"put", p, "--json", "--no-copy"}, shaOf(stripped)},
		{[]string{"put", p, "--json", "--no-copy", "--keep-gps"}, shaOf(orig)},
	} {
		out, errs, err := run(t, "", tc.args...)
		if err != nil {
			t.Fatal(err, errs)
		}
		var fr api.FinalizeResponse
		json.Unmarshal([]byte(out), &fr)
		if got := fr.Manifest.Files[0].SHA256; got != tc.want {
			t.Fatalf("%v: uploaded sha %s, want %s", tc.args, got, tc.want)
		}
	}
	if b, _ := os.ReadFile(p); !bytes.Equal(b, orig) {
		t.Fatal("js modified the file on disk")
	}
}

func TestPutStripsGPSFromHEIC(t *testing.T) {
	testServer(t)
	orig := append([]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic\x00\x00\x00\x06Exif\x00\x00"),
		exiftest.TIFF(binary.BigEndian, true)...)
	p := filepath.Join(t.TempDir(), "IMG_0001.HEIC")
	os.WriteFile(p, orig, 0o644)
	out, errs, err := run(t, "", "put", p, "--json", "--no-copy")
	if err != nil {
		t.Fatal(err, errs)
	}
	var fr api.FinalizeResponse
	json.Unmarshal([]byte(out), &fr)
	stripped, _ := exifgps.Strip(orig)
	h := sha256.Sum256(stripped)
	if fr.Manifest.Files[0].SHA256 != hex.EncodeToString(h[:]) {
		t.Fatal("HEIC was uploaded with its GPS")
	}
}

func TestTokenSetRemembersServerWithKeychain(t *testing.T) {
	keyring.MockInit()
	t.Setenv("JS_NO_KEYCHAIN", "")
	t.Setenv("JS_TOKEN", "")
	t.Setenv("JS_SERVER", "")
	t.Setenv("JS_CONFIG_DIR", t.TempDir())
	if _, errs, err := run(t, "", "token", "set", "--server", "https://js.example/", "js_secret"); err != nil {
		t.Fatal(err, errs)
	}
	if got := resolveServer(""); got != "https://js.example" {
		t.Fatalf("server after token set = %q", got)
	}
	if got := resolveToken("https://js.example"); got != "js_secret" {
		t.Fatalf("token = %q", got)
	}
	if readConfig()["token"] != "" {
		t.Fatal("token written to the config file although the Keychain worked")
	}
}

func TestCLICollabFlow(t *testing.T) {
	base := testServer(t)
	p := writeTemp(t, "notes.md", "# Notes\n\nFirst draft.\n")
	out, _, err := run(t, "", p, "--collab", "--json", "--no-copy")
	if err != nil {
		t.Fatal(err)
	}
	var fr api.FinalizeResponse
	json.Unmarshal([]byte(out), &fr)
	slug := fr.Manifest.Slug
	if !fr.Manifest.Collab {
		t.Fatalf("manifest: %+v", fr.Manifest)
	}

	// A recipient edits and comments through the public routes.
	post := func(path, body string) {
		t.Helper()
		r, err := http.Post(base+"/"+slug+path, "application/json", strings.NewReader(body))
		if err != nil || r.StatusCode != 201 {
			t.Fatalf("POST %s: %v %v", path, r.Status, err)
		}
		r.Body.Close()
	}
	post("/edits", `{"base_version":1,"author":"Ana","body":"# Notes\n\nSecond draft.\n"}`)
	post("/comments", `{"author":"Ana","body":"Looks good"}`)

	// Export back to Markdown.
	if out, _, err := run(t, "", "read", slug, "--text"); err != nil || out != "# Notes\n\nSecond draft.\n" {
		t.Fatalf("read: %q %v", out, err)
	}

	// Publishing the stale local file is refused; after a pull the merged file goes through,
	// and the share URL works wherever a slug does.
	_, _, err = run(t, "", p, "--update", slug, "--no-copy")
	if err == nil || !strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), "js pull "+slug) {
		t.Fatalf("update over link edits: %v", err)
	}
	if out, _, err := run(t, "", "pull", base+"/"+slug, p); err != nil || !strings.Contains(out, "v2 of") {
		t.Fatalf("pull: %q %v", out, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "# Notes\n\nSecond draft.\n" {
		t.Fatalf("pulled file: %q", b)
	}
	os.WriteFile(p, []byte("# Notes\n\nSecond draft, with my reply.\n"), 0o644)
	if _, _, err := run(t, "", p, "--update", base+"/"+slug, "--no-copy"); err != nil {
		t.Fatalf("update after pull: %v", err)
	}
	post("/edits", `{"base_version":3,"author":"Ana","body":"# Notes\n\nThird draft.\n"}`)
	if out, _, err := run(t, "", "pull", slug, "-"); err != nil || out != "# Notes\n\nThird draft.\n" {
		t.Fatalf("pull to stdout: %q %v", out, err)
	}
	post("/edits", `{"base_version":4,"author":"Ana","body":"# Notes\n\nFourth draft.\n"}`)
	_, _, err = run(t, "", p, "--update", slug, "--no-copy")
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("update over an edit newer than the pull: %v", err)
	}
	if out, _, err := run(t, "", "accept", slug); err != nil || !strings.Contains(out, "v5 accepted") {
		t.Fatalf("accept: %q %v", out, err)
	}
	if _, _, err := run(t, "", p, "--update", slug, "--force", "--no-copy"); err != nil {
		t.Fatalf("forced update: %v", err)
	}

	out, _, err = run(t, "", "comment", "ls", slug)
	if err != nil || !strings.Contains(out, "Looks good") || !strings.Contains(out, "Ana") {
		t.Fatalf("comment ls: %q %v", out, err)
	}
	if out, _, err := run(t, "", "comment", "rm", slug, "1"); err != nil || !strings.Contains(out, "removed comment 1") {
		t.Fatalf("comment rm: %q %v", out, err)
	}
	if out, _, _ := run(t, "", "comment", "ls", slug); strings.Contains(out, "Looks good") {
		t.Fatalf("comment still listed: %q", out)
	}

	if out, _, err := run(t, "", "collab", slug, "off"); err != nil || !strings.Contains(out, "collab off") {
		t.Fatalf("collab off: %q %v", out, err)
	}
	if out, _, _ := run(t, "", "info", slug); strings.Contains(out, "Collab:") {
		t.Fatalf("info after off: %q", out)
	}
	if _, _, err := run(t, "", p, "--update", slug, "--collab", "--no-copy"); err == nil || !strings.Contains(err.Error(), "js collab") {
		t.Fatalf("--update with --collab: %v", err)
	}
	if _, _, err := run(t, "", p, "--force", "--no-copy"); err == nil || !strings.Contains(err.Error(), "--update") {
		t.Fatalf("--force alone: %v", err)
	}
	if _, _, err := run(t, "", "collab", slug, "maybe"); err == nil {
		t.Fatal("collab maybe accepted")
	}
	// Not for other kinds.
	txt := writeTemp(t, "a.bin", "\x00\x01")
	if _, _, err := run(t, "", txt, "--collab", "--no-copy"); err == nil || !strings.Contains(err.Error(), "Markdown") {
		t.Fatalf("collab on a binary: %v", err)
	}
}
