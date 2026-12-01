package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/web"
)

const browserUA = "Mozilla/5.0 test"

const docV1 = "# Plan\n\nThe launch is planned for March, pending review.\n\nUnchanged end.\n"
const docV2 = "# Plan\n\nThe launch is planned for April, pending review.\n\nUnchanged end.\n\nA new paragraph.\n"

func mdReq(collab bool) api.CreateShareRequest {
	return api.CreateShareRequest{Title: "notes.md", Collab: collab, Files: []api.FileSpec{{Path: "notes.md", MIME: "text/markdown"}}}
}

// post sends JSON to a public route of the main host, without a token.
func (e *testEnv) post(path string, body any) *http.Response {
	e.t.Helper()
	return e.do("POST", path, "", body, "Content-Type", "application/json")
}

func (e *testEnv) page(path string) (*http.Response, string) {
	e.t.Helper()
	r := e.do("GET", path, "", nil, "User-Agent", browserUA)
	return r, readBody(r)
}

func (e *testEnv) edit(slug string, base int, author, body string) *http.Response {
	e.t.Helper()
	return e.post("/"+slug+"/edits", map[string]any{"base_version": base, "author": author, "body": body})
}

func wantStatus(t *testing.T, r *http.Response, code int) string {
	t.Helper()
	b := readBody(r)
	if r.StatusCode != code {
		t.Fatalf("status %d, want %d: %s", r.StatusCode, code, b)
	}
	return b
}

func TestNonCollabShareStaysReadOnly(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(false), docV1).Manifest.Slug
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 404)
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": "hi"}), 404)
	wantStatus(t, e.post("/"+slug+"/restore", map[string]any{"author": "Ana", "version": 1}), 404)
	wantStatus(t, e.post("/"+slug+"/comments/1/resolve", map[string]any{"author": "Ana"}), 404)
	wantStatus(t, e.do("GET", "/"+slug+"/comments", "", nil), 404)
	wantStatus(t, e.do("GET", "/"+slug+"/versions/1/raw", "", nil), 404)
	r, body := e.page("/" + slug)
	if csp := r.Header.Get("Content-Security-Policy"); strings.Contains(csp, "script-src") || strings.Contains(csp, "connect-src") {
		t.Fatalf("scripts allowed on a normal share: %s", csp)
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "collab") {
		t.Fatal("normal share page carries collab markup")
	}
	m := decode[api.Manifest](t, e.do("GET", "/"+slug+".json", "", nil))
	if m.Collab || m.CommentsURL != "" {
		t.Fatalf("manifest: %+v", m)
	}
}

func TestCollabCreateAndPatchValidation(t *testing.T) {
	e := newTestServer(t)
	one := 1
	bad := []api.CreateShareRequest{
		{Collab: true, Files: []api.FileSpec{{Path: "a.txt", MIME: "text/plain", SHA256: sha("x"), Size: 1}}},
		{Collab: true, MaxViews: &one, Files: []api.FileSpec{{Path: "a.md", SHA256: sha("x"), Size: 1}}},
		{Collab: true, Files: []api.FileSpec{{Path: "a.md", SHA256: sha("x"), Size: 1}, {Path: "b.md", SHA256: sha("y"), Size: 1}}},
	}
	for i, req := range bad {
		if r := e.do("POST", "/v1/shares", e.token, req); r.StatusCode != 400 {
			t.Fatalf("case %d: %s %s", i, r.Status, readBody(r))
		}
	}
	// A view-limited share cannot be switched to collab, and a collab share cannot take a view limit.
	limited := e.publish(api.CreateShareRequest{MaxViews: &one, Files: []api.FileSpec{{Path: "a.md"}}}, docV1).Manifest.Slug
	on := true
	wantStatus(t, e.do("PATCH", "/v1/shares/"+limited, e.token, api.UpdateShareRequest{Collab: &on}), 400)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	wantStatus(t, e.do("PATCH", "/v1/shares/"+slug, e.token, api.UpdateShareRequest{MaxViews: &one}), 400)
	m := decode[api.Manifest](t, e.do("GET", "/"+slug+".json", "", nil))
	if !m.Collab || m.CommentsURL != e.ts.URL+"/"+slug+"/comments" {
		t.Fatalf("manifest: %+v", m)
	}
}

func TestCollabEditFlow(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug

	r, body := e.page("/" + slug)
	if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "connect-src 'self'") ||
		strings.Contains(csp, "unsafe-inline' 'self'") || !strings.Contains(csp, "form-action 'none'") {
		t.Fatalf("csp %s", csp)
	}
	for _, want := range []string{`src="/static/collab.js?v=`, `id="editor"`, "planned for March", `data-version="1"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("page lacks %q", want)
		}
	}
	if js := e.do("GET", "/static/collab.js", "", nil); js.StatusCode != 200 || !strings.HasPrefix(js.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("collab.js: %s", js.Status)
	}

	wantStatus(t, e.edit(slug, 1, "Ana", docV1), 200) // unchanged text is not a version
	if got := wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201); !strings.Contains(got, `"version":2`) {
		t.Fatal(got)
	}

	_, final := e.page("/" + slug)
	if !strings.Contains(final, "planned for April") || strings.Contains(final, "<del>") || !strings.Contains(final, "v2 · Ana") {
		t.Fatalf("final view: %s", final)
	}
	_, changes := e.page("/" + slug + "?view=changes")
	for _, want := range []string{"<del>March,</del>", "<ins>April,</ins>", `class="d-add"`, "A new paragraph.", "Changes from v1 to v2"} {
		if !strings.Contains(changes, want) {
			t.Fatalf("changes view lacks %q: %s", want, changes)
		}
	}

	// Export: the raw URL and the per-version downloads are plain Markdown.
	if got := readBody(e.do("GET", "/"+slug+"/raw", "", nil)); got != docV2 {
		t.Fatalf("raw: %q", got)
	}
	v1 := e.do("GET", "/"+slug+"/versions/1/raw", "", nil)
	if cd := v1.Header.Get("Content-Disposition"); !strings.Contains(cd, "notes-v1.md") || !strings.HasPrefix(v1.Header.Get("Content-Type"), "text/markdown") {
		t.Fatalf("download headers: %q %q", cd, v1.Header.Get("Content-Type"))
	}
	if got := readBody(v1); got != docV1 {
		t.Fatalf("v1 download: %q", got)
	}
	wantStatus(t, e.do("GET", "/"+slug+"/versions/9/raw", "", nil), 404)

	// Restore v1 as a new version; restoring what is already current changes nothing.
	wantStatus(t, e.post("/"+slug+"/restore", map[string]any{"version": 1, "author": "Bob"}), 201)
	wantStatus(t, e.post("/"+slug+"/restore", map[string]any{"version": 1, "author": "Bob"}), 200)
	if got := readBody(e.do("GET", "/"+slug+"/raw", "", nil)); got != docV1 {
		t.Fatalf("after restore: %q", got)
	}
	_, changes = e.page("/" + slug + "?view=changes")
	if !strings.Contains(changes, "No changes between these versions") {
		t.Fatalf("restored text should show no changes: %s", changes)
	}
	_, one := e.page("/" + slug + "?from=1&to=2")
	if !strings.Contains(one, "<ins>April,</ins>") {
		t.Fatal("per-version diff")
	}
	if r, _ := e.page("/" + slug + "?from=0&to=2"); r.StatusCode != 404 {
		t.Fatalf("from below floor: %s", r.Status)
	}
	if r, _ := e.page("/" + slug + "?from=2&to=9"); r.StatusCode != 404 {
		t.Fatalf("to past current: %s", r.Status)
	}
}

func TestCollabEditConflict(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201)
	if got := wantStatus(t, e.edit(slug, 1, "Bob", docV1+"\nBob's line.\n"), 409); !strings.Contains(got, `"current_version":2`) {
		t.Fatal(got)
	}
	if got := readBody(e.do("GET", "/"+slug+"/raw", "", nil)); got != docV2 {
		t.Fatalf("Ana's save was lost: %q", got)
	}
}

func TestCollabWriteLimits(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	wantStatus(t, e.do("POST", "/"+slug+"/edits", "", map[string]any{"base_version": 1, "author": "Ana", "body": docV2}, "Content-Type", "text/plain"), 415)
	wantStatus(t, e.do("POST", "/"+slug+"/edits", "", []byte("base_version=1"), "Content-Type", "application/x-www-form-urlencoded"), 415)
	wantStatus(t, e.edit(slug, 1, "", docV2), 400)
	wantStatus(t, e.edit(slug, 1, strings.Repeat("n", 61), docV2), 400)
	wantStatus(t, e.edit(slug, 1, "A\nna", docV2), 400)
	wantStatus(t, e.edit(slug, 1, "Ana", "   \n"), 400)
	wantStatus(t, e.edit(slug, 1, "Ana", strings.Repeat("a", maxCollabDoc+1)), 413)
	wantStatus(t, e.edit(slug, 1, "Ana", strings.Repeat("a", maxCollabDoc)), 201)
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": strings.Repeat("c", maxCommentRunes+1)}), 400)
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": " "}), 400)
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": strings.Repeat("c", maxCommentRunes)}), 201)

	// Expired shares refuse writes and reads of history.
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/expire", e.token, nil), 200)
	wantStatus(t, e.edit(slug, 2, "Ana", docV2), 410)
	wantStatus(t, e.do("GET", "/"+slug+"/comments", "", nil), 410)
	wantStatus(t, e.do("GET", "/"+slug+"/versions/1/raw", "", nil), 410)
}

func TestCollabWriteRateLimit(t *testing.T) {
	e := newTestServerWith(t, func(c *Config) { c.Limits = Limits{PerSec: 1000, Burst: 1000} })
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	last := 0
	for i := 0; i <= collabWritesPerMin; i++ {
		r := e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": "c" + strconv.Itoa(i)})
		readBody(r)
		last = r.StatusCode
	}
	if last != 429 {
		t.Fatalf("write %d got %d, want 429", collabWritesPerMin+1, last)
	}
}

func TestCollabComments(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	quote := "The launch is planned for March, pending review."
	root := decode[api.Comment](t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": "Is March confirmed?", "quote": quote + "\n\n"}))
	if root.ID == 0 || root.Quote != quote || root.Anchor == "" || root.Version != 1 {
		t.Fatalf("root: %+v", root)
	}
	reply := decode[api.Comment](t, e.post("/"+slug+"/comments", map[string]any{"author": "Felipe", "body": "Yes.", "parent_id": root.ID}))
	if reply.ParentID == nil || *reply.ParentID != root.ID {
		t.Fatalf("reply: %+v", reply)
	}
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "x", "body": "y", "parent_id": reply.ID}), 400)
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "x", "body": "y", "parent_id": 999}), 400)

	_, body := e.page("/" + slug)
	for _, want := range []string{"Is March confirmed?", "Yes.", "(1 open)", `href="#t` + strconv.FormatInt(root.ID, 10) + `"`, "💬 1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("page lacks %q", want)
		}
	}

	id := strconv.FormatInt(root.ID, 10)
	wantStatus(t, e.post("/"+slug+"/comments/"+strconv.FormatInt(reply.ID, 10)+"/resolve", map[string]any{"author": "Felipe"}), 404)
	wantStatus(t, e.post("/"+slug+"/comments/"+id+"/resolve", map[string]any{"author": ""}), 400)
	wantStatus(t, e.post("/"+slug+"/comments/"+id+"/resolve", map[string]any{"author": "Felipe"}), 200)
	list := decode[[]api.Comment](t, e.do("GET", "/"+slug+"/comments", "", nil))
	if len(list) != 2 || list[0].ResolvedAt == nil || list[0].ResolvedBy != "Felipe" {
		t.Fatalf("list: %+v", list)
	}
	_, body = e.page("/" + slug)
	if !strings.Contains(body, "(0 open)") || !strings.Contains(body, "Resolved (1)") || !strings.Contains(body, "Resolved by Felipe") || strings.Contains(body, "💬") {
		t.Fatalf("resolved thread not tucked away: %s", body)
	}
	wantStatus(t, e.post("/"+slug+"/comments/"+id+"/reopen", map[string]any{"author": "Ana"}), 200)

	// When the paragraph is edited the thread stays, marked as being on earlier text.
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201)
	_, body = e.page("/" + slug)
	if !strings.Contains(body, "On earlier text") || !strings.Contains(body, "planned for March") || strings.Contains(body, "💬") {
		t.Fatalf("detached thread: %s", body)
	}

	// Owner moderation needs the token and removes the thread with its replies.
	wantStatus(t, e.do("DELETE", "/v1/shares/"+slug+"/comments/"+id, "", nil), 401)
	wantStatus(t, e.do("DELETE", "/v1/shares/"+slug+"/comments/"+id, e.token, nil), 204)
	wantStatus(t, e.do("DELETE", "/v1/shares/"+slug+"/comments/"+id, e.token, nil), 404)
	if list := decode[[]api.Comment](t, e.do("GET", "/"+slug+"/comments", "", nil)); len(list) != 0 {
		t.Fatalf("left: %+v", list)
	}
}

func TestCollabEscapesNamesAndComments(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	evil := `<script>alert(1)</script>`
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": evil, "body": evil + `<img src=x onerror=alert(2)>`}), 201)
	wantStatus(t, e.edit(slug, 1, `"><b>Mallory`, docV1+"\n"+evil+"\n\n<a href=\"javascript:alert(3)\">x</a>\n"), 201)
	for _, path := range []string{"/" + slug, "/" + slug + "?view=changes"} {
		_, body := e.page(path)
		if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img src=x") || strings.Contains(body, "<b>Mallory") || strings.Contains(body, `href="javascript:`) {
			t.Fatalf("%s: unescaped input on the page: %s", path, body)
		}
		if !strings.Contains(body, "&lt;script&gt;alert(1)") {
			t.Fatalf("%s: comment text missing", path)
		}
	}
}

func TestCollabHistoryFloor(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(false), "# Secret draft\n\nRemove me.\n").Manifest.Slug
	// The owner replaces the text, then turns collab on: v1 must stay private.
	up := mdReq(false)
	up.Files[0].SHA256, up.Files[0].Size = sha(docV1), int64(len(docV1))
	cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up))
	if !cr.Uploads[0].Exists {
		loc := e.tusCreate(sha(docV1), len(docV1))
		readBody(e.tusPatch(loc, 0, []byte(docV1)))
	}
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/finalize", e.token, nil), 200)
	on := true
	wantStatus(t, e.do("PATCH", "/v1/shares/"+slug, e.token, api.UpdateShareRequest{Collab: &on}), 200)

	wantStatus(t, e.do("GET", "/"+slug+"/versions/1/raw", "", nil), 404)
	wantStatus(t, e.post("/"+slug+"/restore", map[string]any{"version": 1, "author": "Ana"}), 404)
	if r, _ := e.page("/" + slug + "?from=1&to=2"); r.StatusCode != 404 {
		t.Fatalf("diff below floor: %s", r.Status)
	}
	wantStatus(t, e.edit(slug, 2, "Ana", docV2), 201)
	for _, path := range []string{"/" + slug, "/" + slug + "?view=changes"} {
		_, body := e.page(path)
		if strings.Contains(body, "Secret draft") || strings.Contains(body, "/versions/1/raw") || strings.Contains(body, "from=1") {
			t.Fatalf("%s leaks the version before collab: %s", path, body)
		}
		if !strings.Contains(body, "/versions/2/raw") {
			t.Fatalf("%s: history missing", path)
		}
	}
	_, changes := e.page("/" + slug + "?view=changes")
	if !strings.Contains(changes, "Changes from v2 to v3") {
		t.Fatalf("baseline should be the floor: %s", changes)
	}
}

func TestCollabOffIsReadOnly(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201)
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": "note"}), 201)
	off := false
	wantStatus(t, e.do("PATCH", "/v1/shares/"+slug, e.token, api.UpdateShareRequest{Collab: &off}), 200)
	wantStatus(t, e.edit(slug, 2, "Ana", docV1), 404)
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": "more"}), 404)
	r, body := e.page("/" + slug + "?view=changes")
	if strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src") || strings.Contains(body, "<script") || strings.Contains(body, `id="editor"`) {
		t.Fatal("read-only page still carries the editor or scripts")
	}
	if !strings.Contains(body, "<ins>April,</ins>") || !strings.Contains(body, "note") {
		t.Fatal("history and comments should stay visible")
	}
}

func TestCollabBaselineAcceptAndUpdate(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201)

	// The owner's file does not have Ana's edit: refuse, then allow with force.
	docV3 := docV1 + "\nOwner's own addition.\n"
	up := mdReq(false)
	up.Files[0].SHA256, up.Files[0].Size = sha(docV3), int64(len(docV3))
	if got := wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up), 409); !strings.Contains(got, "js pull "+slug) || !strings.Contains(got, "--force") {
		t.Fatalf("refusal should say how to proceed: %s", got)
	}
	if got := readBody(e.do("GET", "/"+slug+"/raw", "", nil)); got != docV2 {
		t.Fatalf("refused update changed the share: %q", got)
	}

	// Accepting moves the baseline: nothing left to show.
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/accept", "", nil), 401)
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/accept", e.token, nil), 200)
	_, changes := e.page("/" + slug + "?view=changes")
	if !strings.Contains(changes, "No changes between these versions") || !strings.Contains(changes, "Changes from v2 to v2") {
		t.Fatalf("after accept: %s", changes)
	}
	wantStatus(t, e.edit(slug, 2, "Bob", docV2+"\nBob was here.\n"), 201)
	_, changes = e.page("/" + slug + "?view=changes")
	if !strings.Contains(changes, "Changes from v2 to v3") || !strings.Contains(changes, "Bob was here.") || strings.Contains(changes, "<ins>April,</ins>") {
		t.Fatalf("after accept, only Bob's change should show: %s", changes)
	}

	up.Force = true
	cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up))
	if !cr.Uploads[0].Exists {
		loc := e.tusCreate(sha(docV3), len(docV3))
		readBody(e.tusPatch(loc, 0, []byte(docV3)))
	}
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/finalize", e.token, nil), 200)
	// An owner version becomes the new baseline, and the next update needs no force.
	_, changes = e.page("/" + slug + "?view=changes")
	if !strings.Contains(changes, "Changes from v4 to v4") {
		t.Fatalf("after owner update: %s", changes)
	}
	up.Force = false
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up), 201)
	wantStatus(t, e.do("POST", "/v1/shares/"+e.publish(mdReq(false), docV1).Manifest.Slug+"/accept", e.token, nil), 400)
}

func TestCollabVersionCap(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 1000 versions")
	}
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	sh, _ := e.st.ShareBySlug(t.Context(), slug)
	for v := 1; v < maxCollabVersions; v++ {
		body := docV1 + strconv.Itoa(v)
		sum, size, _ := e.bl.Put(strings.NewReader(body))
		files, _ := e.st.Files(t.Context(), sh.ID, v)
		files[0].SHA256, files[0].Size = sum, size
		if _, err := e.st.AddLinkVersion(t.Context(), sh.ID, v, files, "Ana"); err != nil {
			t.Fatal(err)
		}
	}
	wantStatus(t, e.edit(slug, maxCollabVersions, "Ana", docV2), 409)
}

func TestCollabCommentQuoteMustBeAParagraph(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	// Text that is not a paragraph of the document cannot be attached, however large.
	wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": "x", "quote": strings.Repeat("q", 50000)}), 409)
	long := "# Plan\n\n" + strings.Repeat("A long paragraph. ", 2000) + "\n"
	wantStatus(t, e.edit(slug, 1, "Ana", long), 201)
	c := decode[api.Comment](t, e.post("/"+slug+"/comments", map[string]any{"author": "Ana", "body": "x", "quote": strings.Repeat("A long paragraph. ", 2000)}))
	if len(c.Quote) > 400 || len(c.Anchor) != 64 {
		t.Fatalf("stored quote should be an excerpt: %d bytes, anchor %q", len(c.Quote), c.Anchor)
	}
	_, body := e.page("/" + slug)
	if !strings.Contains(body, "💬 1") {
		t.Fatal("thread not attached to the long paragraph")
	}
}

func TestCollabOwnerNameIsReserved(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	for _, name := range []string{"owner", "Owner", " OWNER "} {
		wantStatus(t, e.edit(slug, 1, name, docV2), 400)
		wantStatus(t, e.post("/"+slug+"/comments", map[string]any{"author": name, "body": "x"}), 400)
	}
}

func blobCount(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	filepath.WalkDir(filepath.Join(dir, "blobs"), func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestCollabConcurrentSavesLeaveNoOrphans(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	before := blobCount(t, e.dataDir)
	var wg sync.WaitGroup
	codes := make([]int, 20)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.edit(slug, 1, "Ana", docV1+"\nwriter "+strconv.Itoa(i)+"\n")
			readBody(r)
			codes[i] = r.StatusCode
		}()
	}
	wg.Wait()
	won := 0
	for _, c := range codes {
		if c == 201 {
			won++
		} else if c != 409 {
			t.Fatalf("status %d", c)
		}
	}
	if won != 1 {
		t.Fatalf("%d saves won from the same base", won)
	}
	if got := blobCount(t, e.dataDir); got != before+1 {
		t.Fatalf("%d blobs stored for one new version", got-before)
	}
}

func TestCollabRestoreReusesStoredContent(t *testing.T) {
	e := newTestServer(t)
	big := "# Big\n\n" + strings.Repeat("0123456789abcdef\n", (maxInlineMarkdown+(1<<20))/17)
	slug := e.publish(mdReq(true), big).Manifest.Slug
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201)
	before := blobCount(t, e.dataDir)
	wantStatus(t, e.post("/"+slug+"/restore", map[string]any{"version": 1, "author": "Ana"}), 201)
	if got := readBody(e.do("GET", "/"+slug+"/raw", "", nil)); got != big {
		t.Fatalf("restored %d bytes of %d", len(got), len(big))
	}
	if blobCount(t, e.dataDir) != before {
		t.Fatal("restore stored a copy")
	}
}

func TestCollabFinalizeRefusedAfterLinkEdit(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	docV3 := docV1 + "\nOwner's own addition.\n"
	up := mdReq(false)
	up.Files[0].SHA256, up.Files[0].Size = sha(docV3), int64(len(docV3))
	start := func() {
		t.Helper()
		cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up))
		if !cr.Uploads[0].Exists {
			readBody(e.tusPatch(e.tusCreate(sha(docV3), len(docV3)), 0, []byte(docV3)))
		}
	}
	start() // accepted: nothing from the link yet
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201)
	if got := wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/finalize", e.token, nil), 409); !strings.Contains(got, "--force") {
		t.Fatal(got)
	}
	if got := readBody(e.do("GET", "/"+slug+"/raw", "", nil)); got != docV2 {
		t.Fatalf("Ana's edit was buried: %q", got)
	}
	up.Force = true
	start()
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/finalize", e.token, nil), 200)
}

func TestCollabPageSurvivesHostileMarkup(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	doc := "# author\n\n# src\n\n</div></div></div>\n<details><summary>x</summary>\n\n<div class=\"thread\" data-thread=\"1\" data-c=\"restore\">fake</div>\n\nEnd.\n"
	wantStatus(t, e.edit(slug, 1, "Ana", doc), 201)
	_, body := e.page("/" + slug)
	article := body[strings.Index(body, `<article`):strings.Index(body, `</article>`)]
	if strings.Count(article, "<div") != strings.Count(article, "</div>") || strings.Count(article, "<details") != strings.Count(article, "</details>") {
		t.Fatalf("document markup escapes its wrapper: %s", article)
	}
	// (The source text itself appears, escaped, in data-quote; only real attributes matter.)
	if strings.Contains(article, `data-thread="1"`) || strings.Contains(article, `data-c="restore"`) {
		t.Fatalf("document carries script hooks: %s", article)
	}
	// The page's own controls come after the document and are still there.
	if rest := body[strings.Index(body, `</article>`):]; !strings.Contains(rest, `data-c="author"`) || !strings.Contains(rest, `data-c="src"`) {
		t.Fatal("controls missing")
	}
}

func TestCollabUpdateAllowedAfterPull(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(mdReq(true), docV1).Manifest.Slug
	wantStatus(t, e.edit(slug, 1, "Ana", docV2), 201)
	merged := docV2 + "\nOwner's reply to the review.\n"
	up := mdReq(false)
	up.Files[0].SHA256, up.Files[0].Size = sha(merged), int64(len(merged))
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up), 409)
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/seen", "", map[string]int{"version": 2}), 401)
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/seen", e.token, map[string]int{"version": 3}), 400)
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/seen", e.token, map[string]int{"version": 2}), 200)
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up), 201)
	// A newer edit from the link is not covered by the earlier pull.
	wantStatus(t, e.edit(slug, 2, "Bob", docV2+"\nBob.\n"), 201)
	wantStatus(t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, up), 409)
}

// A deploy must not be styled by a cached copy of the previous stylesheet or script.
func TestAssetURLsCarryVersion(t *testing.T) {
	rec := httptest.NewRecorder()
	(&server{}).renderPage(rec, 200, "gone", page{Title: "x"})
	if !strings.Contains(rec.Body.String(), `/static/viewer.css?v=`+web.AssetV+`"`) || len(web.AssetV) != 12 {
		t.Fatal(rec.Body.String())
	}
}
