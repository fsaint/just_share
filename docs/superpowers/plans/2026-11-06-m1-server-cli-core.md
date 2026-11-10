# M1 — Server + CLI Core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run `jsd` on localhost and have `js <file>` return a link. The link renders HTML, Markdown, images, MP4 video and other files, supports expiry and revive, and exposes a JSON manifest that `js read` can consume.

**Architecture:** One Go module with two binaries.
- `jsd` (server) uses SQLite for metadata and a content-addressed filesystem blob store. A tus endpoint handles resumable uploads.
- It answers on two hostnames. The main host serves the viewer, API and manifest. The content host serves only user bytes, with a CSP sandbox header.
- `js` (CLI) shares the `internal/api` types and client with the server.

**Tech Stack:** Go 1.26, `net/http` (1.22+ pattern routing), `modernc.org/sqlite`, `github.com/tus/tusd/v2` (handler + filestore), `github.com/yuin/goldmark` + `github.com/alecthomas/chroma/v2` + `github.com/microcosm-cc/bluemonday`, `github.com/spf13/cobra`, `github.com/zalando/go-keyring`, `github.com/atotto/clipboard`.

**Spec:** `docs/SPEC.md` (v0.3), sections 1, 2 (MVP rows for CLI, Server and Viewer), 2a (the manifest only), 3, 5, 6 and 7.

## Global Constraints
- Module path `github.com/fsaint/justshare`. Default listen address `:8790`.
- Main base URL flag `--base` (default `http://localhost:8790`). Content base URL flag `--content-base` (default `http://127.0.0.1:8790`). In development the two differ by hostname only (`localhost` vs `127.0.0.1`), so host routing can be tested locally.
- Data dir flag `--data` (default `~/justshare/data`). It holds the DB at `<data>/js.db`, blobs at `<data>/blobs/<sha[0:2]>/<sha>`, and tus temp files at `<data>/uploads/`.
- Slugs are 8 chars from `[0-9A-Za-z]` using `crypto/rand`. Custom slugs match `^[a-z0-9][a-z0-9-]{2,63}$`.
- Kinds: `html | markdown | image | video | document | file | bundle | text`. `document` covers the extensions `pdf, docx, doc, xlsx, xls, pptx, ppt, key, pages, numbers, odt, ods, odp, rtf`. Visibility: `public | password | private`. Bundle and password are modelled in the schema but not implemented in M1.
- **Shares never expire by default.** `expires_at` and `max_views` are NULL unless set.
- Expired blobs are purged after a **7-day grace** period. A share can be revived during the grace period.
- Token scopes: `shares:read`, `shares:write`, `comments:write`. Tokens look like `js_` + 32 base62 chars, and are stored as hex sha256.
- Every content-host response carries `Content-Security-Policy: sandbox allow-scripts allow-popups allow-forms`, plus `X-Content-Type-Options: nosniff`. The main host never serves user HTML as a document.
- Per-file cap flag `--max-file` (default 5 GB). tus chunk size in the CLI is 50 MB.
- Every CLI command supports `--json`. `--server` defaults to `$JS_SERVER`, then the config file, then `http://localhost:8790`.

## Review Focus
1. **Hostile file paths.** Names like `../../etc/passwd`, names with spaces or unicode, and absolute paths must be normalized to a clean relative path or rejected with 400. Bytes must never be written or read outside `<data>`. (Task 4)
2. **Concurrent `--once` views.** When two viewers race on a share with `max_views=1`, exactly one gets 200 and the other gets 410. (Task 3)
3. **Interrupted or mismatched uploads.** A sha256 mismatch, or finalizing before all blobs exist, must return 409 and leave no half-created version. A resumed tus upload must produce the correct blob. (Task 5)
4. **Range requests for video.** iOS Safari sends `Range: bytes=0-1` and needs a 206 with the correct `Content-Range`. HEAD must work too. (Task 7)
5. **Content-host escapes.** The CSP sandbox header must be present on every non-PDF content-host response, including 404s. A file named `.pdf` that isn't actually a PDF is sniffed as non-PDF and gets the sandbox header. A markdown file containing `<script>` renders with the script removed. The main host must refuse `raw` HTML as a document: it redirects to the content host. (Tasks 6, 7)

---

### Task 1: Module scaffold, slugs, kind detection, TTL parsing

**Files:**
- Create: `go.mod`, `.gitignore` (`/dist`, `*.db`, `/data`), `internal/share/slug.go`, `internal/share/kind.go`, `internal/share/ttl.go`
- Test: `internal/share/share_test.go`

**Interfaces:**
- Produces:
  - `share.NewSlug() string`
  - `share.ValidCustomSlug(s string) bool`
  - `type Kind string` with consts `KindHTML, KindMarkdown, KindImage, KindVideo, KindDocument, KindFile, KindBundle, KindText`
  - `share.DetectKind(filename, mime string) Kind`
  - `share.ParseTTL(s string) (time.Duration, error)`, which accepts Go durations plus a `d` suffix for days and a `w` suffix for weeks

- [ ] **Step 1:** Run `git init`, `go mod init github.com/fsaint/justshare`, and write the failing tests:
```go
func TestNewSlug(t *testing.T) {
  s := NewSlug(); if len(s) != 8 || !regexp.MustCompile(`^[0-9A-Za-z]{8}$`).MatchString(s) { t.Fatal(s) }
  if NewSlug() == s { t.Fatal("not random") }
}
func TestValidCustomSlug(t *testing.T) {
  for _, ok := range []string{"q3-report", "abc"} { if !ValidCustomSlug(ok) { t.Error(ok) } }
  for _, bad := range []string{"ab", "-abc", "Q3", "a/b", "v1", "raw", "llms.txt"} { if ValidCustomSlug(bad) { t.Error(bad) } }
}
func TestDetectKind(t *testing.T) {
  cases := map[[2]string]Kind{
    {"r.html", ""}: KindHTML, {"r.htm", ""}: KindHTML, {"n.md", ""}: KindMarkdown, {"n.markdown", ""}: KindMarkdown,
    {"a.png", ""}: KindImage, {"a.JPG", ""}: KindImage, {"a.webp", ""}: KindImage, {"v.mp4", ""}: KindVideo, {"v.mov", ""}: KindVideo,
    {"x.txt", ""}: KindText, {"x.zip", ""}: KindFile, {"c.pdf", ""}: KindDocument, {"c.DOCX", ""}: KindDocument, {"s.xlsx", ""}: KindDocument, {"noext", "application/pdf"}: KindDocument, {"noext", "image/png"}: KindImage, {"noext", ""}: KindFile,
  }
  for in, want := range cases { if got := DetectKind(in[0], in[1]); got != want { t.Errorf("%v: %s", in, got) } }
}
func TestParseTTL(t *testing.T) {
  for in, want := range map[string]time.Duration{"90m": 90 * time.Minute, "24h": 24 * time.Hour, "7d": 168 * time.Hour, "2w": 336 * time.Hour} {
    got, err := ParseTTL(in); if err != nil || got != want { t.Errorf("%s: %v %v", in, got, err) }
  }
  for _, bad := range []string{"", "0", "-1h", "abc"} { if _, err := ParseTTL(bad); err == nil { t.Error(bad) } }
}
```
Reserved slugs, which `ValidCustomSlug` rejects: `v1, raw, mcp, healthz, llms.txt, appcast.xml, login, dashboard, static`. The regex already excludes anything containing `.`.
- [ ] **Step 2:** `go test ./internal/share/` → FAIL (undefined).
- [ ] **Step 3:** Implement. `DetectKind` checks the lower-cased extension first and falls back to the MIME prefix (`image/`, `video/`, `text/html`, `text/markdown`).
- [ ] **Step 4:** `go test ./internal/share/` → PASS.
- [ ] **Step 5:** Commit: `feat: scaffold module, slugs, kind detection, TTL parsing`.

### Task 2: Content-addressed blob store

**Files:**
- Create: `internal/blob/blob.go`
- Test: `internal/blob/blob_test.go`

**Interfaces:**
- Produces:
  - `blob.New(root string) (*Store, error)`, which creates `root`
  - `(*Store).Put(r io.Reader) (sha string, size int64, err error)`: writes to a temp file in `root`, hashes while writing, then renames to `root/<sha[0:2]>/<sha>`. It is idempotent.
  - `(*Store).Adopt(path string) (sha string, size int64, err error)`: hashes an existing file and moves it in. Used for finished tus uploads.
  - `(*Store).Has(sha string) bool`
  - `(*Store).Open(sha string) (*os.File, error)`
  - `(*Store).Delete(sha string) error`
  - `blob.ValidSHA(s string) bool` (64 lower-case hex)

- [ ] **Step 1:** Failing tests:
  - `TestPutOpenRoundTrip`: puts `"hello"` and gets sha `2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824` with size 5. `Open` reads `"hello"`.
  - `TestPutIdempotent`: putting the same bytes twice gives the same sha and one file on disk.
  - `TestOpenRejectsBadSHA`: `Open("../../etc/passwd")` and `Open("ABC")` return an error, and `ValidSHA` is false for both.
  - `TestDelete`: after `Delete`, `Has` is false.
- [ ] **Step 2:** `go test ./internal/blob/` → FAIL.
- [ ] **Step 3:** Implement. Every method that takes a sha calls `ValidSHA` first.
- [ ] **Step 4:** `go test ./internal/blob/` → PASS.
- [ ] **Step 5:** Commit: `feat: content-addressed blob store`.

### Task 3: SQLite store, migrations, shares, versions, views, tokens

**Files:**
- Create: `internal/store/store.go` (Open, migrations via `PRAGMA user_version`, WAL, `busy_timeout=5000`), `internal/store/schema/001_init.sql` (`go:embed`), `internal/store/shares.go`, `internal/store/tokens.go`
- Test: `internal/store/store_test.go`

**Interfaces:**
- Consumes: `share.Kind`, `share.NewSlug`
- Produces:
  - `store.Open(path string) (*Store, error)`. Seeds user id 1, `role=owner`, if there are no users.
  - Types:
    ```go
    type Share struct { ID int64; Slug string; UserID int64; Kind share.Kind; Title, Visibility string; ExpiresAt *time.Time; MaxViews *int; ViewCount int; CurrentVersion int; CreatedAt time.Time; ExpiredAt, DeletedAt *time.Time }
    type File struct { Path, MIME, SHA256 string; Size int64 }
    type NewShare struct { UserID int64; Slug string /* "" = random */; Kind share.Kind; Title string; ExpiresAt *time.Time; MaxViews *int }
    type ListFilter struct { Kind share.Kind; Status string /* "", "active", "expired" */; Q string; Limit int; BeforeID int64 }
    type Token struct { ID, UserID int64; Name string; Scopes []string }
    ```
  - Errors: `ErrNotFound`, `ErrSlugTaken`, `ErrGone` (expired or deleted, or view limit reached)
  - `(*Store).CreateShare(ctx, NewShare) (Share, error)`: on a random-slug collision it retries up to 5 times. On a custom-slug collision it returns `ErrSlugTaken`.
  - `(*Store).AddVersion(ctx, shareID int64, files []File) (version int, err error)`: in one transaction, inserts `share_versions` and `files`, increments the blob refcounts, and sets `current_version`.
  - `(*Store).ShareBySlug(ctx, slug string) (Share, error)`: includes expired shares and excludes deleted ones.
  - `(*Store).Files(ctx, shareID int64, version int) ([]File, error)`
  - `(*Store).ListShares(ctx, userID int64, f ListFilter) ([]Share, error)`, ordered by id desc
  - `(*Store).Expire(ctx, shareID int64, now time.Time) error`
  - `(*Store).Revive(ctx, shareID int64) error`: clears `expired_at`, `expires_at` and `max_views`. Returns `ErrGone` if the blobs were already purged.
  - `(*Store).Delete(ctx, shareID int64, now time.Time) error`
  - `(*Store).Update(ctx, shareID int64, title *string, expiresAt **time.Time, maxViews **int) error`
  - `(*Store).ConsumeView(ctx, slug string, isAgent bool, referrer string, now time.Time) (Share, error)`: atomically, in one `UPDATE … WHERE … RETURNING`, checks that the share is active, increments `view_count`, sets `expired_at` when `view_count` reaches `max_views`, and inserts a `views` row. Returns `ErrGone` if the share is not active.
  - `(*Store).PurgeCandidates(ctx, before time.Time) ([]string /*sha*/, error)`: decrements refcounts for shares expired or deleted before `before`, marks them purged, and returns the shas whose refcount is 0.
  - `(*Store).CreateToken(ctx, userID int64, name string, scopes []string) (plaintext string, Token, error)`
  - `(*Store).TokenByPlaintext(ctx, plaintext string) (Token, error)`: updates `last_used_at`. Revoked tokens return `ErrNotFound`.
  - `(*Store).RevokeToken(ctx, id int64) error`
  - `(*Store).ListTokens(ctx, userID int64) ([]Token, error)`
  - `store.Active(s Share, now time.Time) bool`: not deleted, `expired_at` is nil, `expires_at` is nil or after now, and `max_views` is nil or `view_count < max_views`.
  - `(*Store).SetPending(ctx, shareID int64, files []File) error` and `(*Store).Pending(ctx, shareID int64) ([]File, error)`: these store the file list declared at create time until finalize. `AddVersion` clears it.
- The schema is spec §5, minus passkeys, device codes and comments (those come in M3/M4). Add `purged_at` and `pending_files TEXT` (JSON) to `shares`. Add a unique index on `shares.slug`.
- Only shares with `current_version >= 1` (finalized) are visible to `ConsumeView` and public routes.

- [ ] **Step 1:** Failing tests (each uses `Open(filepath.Join(t.TempDir(),"t.db"))`):
  - `TestCreateShareDefaultsNeverExpire`: `ExpiresAt == nil && MaxViews == nil`, and `Active(s, now.Add(100*365*24*time.Hour))` is true.
  - `TestCustomSlugTaken`: creating `q3-report` a second time returns `ErrSlugTaken`.
  - `TestAddVersionSetsCurrent`: two `AddVersion` calls make `CurrentVersion == 2`. `Files(id, 1)` still returns the v1 files.
  - `TestConsumeViewOnceConcurrent`: with `MaxViews=1`, 10 goroutines call `ConsumeView`. Exactly 1 nil error and 9 `ErrGone`. Afterwards `ShareBySlug` shows `ExpiredAt != nil`.
  - `TestExpiresAtPast`: with `ExpiresAt` set to now−1s, `ConsumeView` returns `ErrGone`.
  - `TestExpireRevive`: `Expire`, then `Active` is false. `Revive`, then `Active` is true.
  - `TestPurge`: two shares point at the same sha and one is expired 8 days ago. `PurgeCandidates(now-7d)` returns no shas, because the refcount is still 1. Expire the second one 8 days ago too, and it returns `[sha]`. `Revive` on the first now returns `ErrGone`.
  - `TestListFilter`: `Status:"expired"` returns only expired shares, and `Q` matches on title.
  - `TestTokens`: create and look up by plaintext; scopes round-trip. After revoke, lookup returns `ErrNotFound`. The plaintext starts with `js_` and is 35 chars, and the DB column holds no plaintext.
- [ ] **Step 2:** `go test ./internal/store/` → FAIL.
- [ ] **Step 3:** Implement. Open with `_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)`. Store times as UTC RFC3339.
- [ ] **Step 4:** `go test -race ./internal/store/` → PASS.
- [ ] **Step 5:** Commit: `feat: sqlite store with shares, versions, atomic views, tokens, purge`.

### Task 4: API types, manifest builder, path normalization

**Files:**
- Create: `internal/api/types.go`, `internal/api/manifest.go`, `internal/api/paths.go`
- Test: `internal/api/api_test.go`

**Interfaces:**
- Consumes: `store.Share`, `store.File`
- Produces:
  ```go
  type CreateShareRequest struct { Kind share.Kind `json:"kind"`; Title string `json:"title"`; Files []FileSpec `json:"files"`; TTL string `json:"ttl,omitempty"`; MaxViews *int `json:"max_views,omitempty"`; Slug string `json:"slug,omitempty"` }
  type FileSpec struct { Path, MIME, SHA256 string; Size int64 } // json: path,mime,sha256,size
  type CreateShareResponse struct { ShareID int64 `json:"share_id"`; Slug string `json:"slug"`; Uploads []UploadTarget `json:"uploads"` }
  type UploadTarget struct { Path string `json:"path"`; SHA256 string `json:"sha256"`; Exists bool `json:"exists"` } // tus endpoint is fixed: /v1/uploads/
  type FinalizeResponse struct { URL string `json:"url"`; Manifest Manifest `json:"manifest"` }
  type Manifest struct { Slug, URL string; Kind share.Kind; Title string; Version int; CreatedAt time.Time; ExpiresAt *time.Time; Status string; Owner Owner; Files []ManifestFile; TextURL string; Media Media; ViewCount int }
  type ManifestFile struct { Path, MIME, SHA256, RawURL string; Size int64 }
  type ErrorResponse struct { Error string `json:"error"`; Status string `json:"status,omitempty"` }
  ```
  - JSON keys are snake_case exactly as in spec §2a. `CreatedAt` serializes as `created_at`, and so on.
  - `api.BuildManifest(base string, s store.Share, files []store.File, now time.Time) Manifest`: `Status` is `"active"` or `"expired"`. `RawURL` is `base + "/" + slug + "/raw/" + url.PathEscape-per-segment(path)`. `TextURL` is `base + "/" + slug + ".md"`.
  - `api.CleanPath(p string) (string, error)`: forward slashes, no leading `/`, no `..` segments after `path.Clean`, no empty result, no NUL, at most 255 bytes.

- [ ] **Step 1:** Failing tests:
  - `TestCleanPath`: `"a/b.html"`→`"a/b.html"`, `"./x.md"`→`"x.md"`, `"my report.html"` stays as is, `"résumé.md"` stays as is. Errors for `"../x"`, `"a/../../x"`, `"/etc/passwd"`, `""`, `"a\x00b"`.
  - `TestManifestJSONShape`: marshal a manifest and unmarshal it into `map[string]any`. Keys `slug, url, kind, title, version, created_at, expires_at, status, owner, files, text_url, media` are present. `expires_at` is `null` for a never-expiring share. `files[0].raw_url == "http://localhost:8790/k7Qz2mPa/raw/my%20report.html"`.
  - `TestManifestExpiredStatus`: a share with `ExpiredAt` set has status `"expired"`.
- [ ] **Step 2:** `go test ./internal/api/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test ./internal/api/` → PASS.
- [ ] **Step 5:** Commit: `feat: api types, manifest builder, path normalization`.

### Task 5: Server: auth middleware, share API, tus uploads, finalize

**Files:**
- Create: `internal/server/server.go` (`Config`, `New`, host dispatch), `internal/server/auth.go`, `internal/server/api_shares.go`, `internal/server/uploads.go`
- Test: `internal/server/api_test.go`, `internal/server/testutil_test.go` (helper `newTestServer(t) (*httptest.Server, *store.Store, token string)`)

**Interfaces:**
- Consumes: Tasks 2–4
- Produces:
  - `type Config struct { Base, ContentBase string; DataDir string; MaxFile int64; Now func() time.Time }`
  - `server.New(cfg Config, st *store.Store, bl *blob.Store) (http.Handler, error)`: if the request's `Host` matches the `ContentBase` host, it serves the content handler (Task 7). Otherwise it serves the main mux.
  - Routes, all requiring `Authorization: Bearer <token>`:
    - `POST /v1/shares` (scope `shares:write`) → 201 `CreateShareResponse`. `Exists` is true for each sha already in the blob store.
    - `POST /v1/shares/{slug}/versions` (`shares:write`): same request body, same response, and it targets the existing share.
    - `POST /v1/shares/{slug}/finalize` → 200 `FinalizeResponse`. Returns 409 `ErrorResponse` if any sha isn't in the blob store.
    - `GET /v1/shares` (`shares:read`), with query `kind,status,q,limit,before` → `[]Manifest`
    - `GET /v1/shares/{slug}` → `Manifest`, including expired shares
    - `PATCH /v1/shares/{slug}` with `{title?, ttl?, max_views?}`. `ttl:""` clears the expiry.
    - `POST /v1/shares/{slug}/expire`, `POST /v1/shares/{slug}/revive` → `Manifest`
    - `DELETE /v1/shares/{slug}` → 204
    - `/v1/uploads/` is a tusd handler (filestore at `<data>/uploads`, `MaxSize=MaxFile`, `BasePath="/v1/uploads/"`). Creation requires the `shares:write` token and `Upload-Metadata` with `sha256` set. On completion (`PreFinishResponseCallback`), the server calls `blob.Adopt`. If the computed sha differs from the metadata, it deletes the upload and the response is a 409 error.
  - Create and versions calls store the declared files with `store.SetPending`. Finalize reads them with `store.Pending`, checks `blob.Has` for each sha, then calls `AddVersion`. This survives a `jsd` restart between create and finalize.
  - 401 for a missing or invalid token. 403 for a missing scope.

- [ ] **Step 1:** Failing tests (driven through `httptest`, with a tiny tus helper in the test file that does POST and then one PATCH):
  - `TestCreateRequiresToken`: no header gives 401. A `shares:read`-only token gives 403.
  - `TestCreateUploadFinalize`: create `{kind:"html", files:[{path:"r.html", sha256:sha("<h1>hi</h1>"), size:11}]}`, upload through tus, finalize. Response `url == base+"/"+slug` and `manifest.version == 1`.
  - `TestDedupExists`: a second create with the same sha gets `uploads[0].exists == true`, and finalize works without uploading.
  - `TestFinalizeMissingBlob`: finalize without uploading gives 409, and `GET /<slug>.json` gives 404.
  - `TestUploadSHAMismatch`: metadata sha differs from the bytes, so the final tus PATCH response is not 2xx and the blob store doesn't contain the bytes.
  - `TestTusResume`: upload half, then HEAD shows `Upload-Offset` equal to half, then PATCH the rest. Finalize works.
  - `TestRejectsBadPath`: `path:"../x"` gives 400.
  - `TestNewVersionSameURL`: `POST /v1/shares/{slug}/versions` plus upload plus finalize gives `manifest.version == 2` with the same slug.
  - `TestPatchExpireRevive`: setting `ttl:"1h"` makes `expires_at` non-null. Expire makes status `expired`. Revive makes status `active`.
  - `TestListStatusFilter`.
- [ ] **Step 2:** `go test ./internal/server/` → FAIL.
- [ ] **Step 3:** Implement. Inject `cfg.Now` everywhere so tests control the clock.
- [ ] **Step 4:** `go test -race ./internal/server/` → PASS.
- [ ] **Step 5:** Commit: `feat: share API, token auth, tus resumable uploads`.

### Task 6: Markdown rendering

**Files:**
- Create: `internal/render/markdown.go`
- Test: `internal/render/markdown_test.go`

**Interfaces:**
- Produces: `render.Markdown(src []byte) (template.HTML, error)`. Uses goldmark with GFM and footnotes, chroma highlighting with CSS classes (style `github`, with a dark variant through `prefers-color-scheme`), then a bluemonday `UGCPolicy` that also allows `class` on `code`/`span`/`pre`. `render.ChromaCSS() string`.

- [ ] **Step 1:** Failing tests:
  - `TestMarkdownBasic`: `# Hi` contains `<h1`.
  - `TestMarkdownTable`: a GFM table contains `<table>`.
  - `TestMarkdownStripsScript`: `"<script>alert(1)</script>\n\n[x](javascript:alert(1))"` output has no `<script` and no `javascript:`.
  - `TestMarkdownCodeHighlight`: a fenced ```go block contains `class="chroma"`.
- [ ] **Step 2:** FAIL → **Step 3:** implement → **Step 4:** `go test ./internal/render/` PASS.
- [ ] **Step 5:** Commit: `feat: sanitized markdown rendering`.

### Task 7: Public viewer, raw, manifest, content host

**Files:**
- Create: `internal/server/public.go`, `internal/server/content.go`, `web/templates/{layout,html,markdown,image,video,document,file,text,gone,uploading}.tmpl`, `web/static/viewer.css`, `web/embed.go` (`go:embed`)
- Test: `internal/server/public_test.go`

**Interfaces:**
- Consumes: Tasks 3–6
- Produces, on the main host:
  - `GET /{slug}`:
    - With `Accept: application/json`, returns the `Manifest` with no view consumed.
    - Otherwise calls `ConsumeView` and renders by kind:
      - `html`: layout plus `<iframe sandbox="allow-scripts allow-popups allow-forms" src="{ContentBase}/{slug}/{version}/{path}">`
      - `markdown`: `render.Markdown`
      - `image`: `<img src=raw>`
      - `video`: `<video controls preload="metadata" playsinline src=raw>`
      - `text`: escaped `<pre>`
      - `document`:
        - PDF: `<iframe src="{ContentBase}/{slug}/{version}/{path}">` with **no** `sandbox` attribute, because Chrome refuses to run its PDF viewer in a sandboxed frame. A download button sits next to it.
        - Other documents: filename, size, type icon and a download button. The client-side docx/xlsx preview comes in M5.
      - `file`: a download link
    - Every response includes `<link rel="alternate" type="application/json" href="/{slug}.json">` and the `Link: </{slug}.json>; rel="alternate"; type="application/json"` header.
  - `GET /{slug}.json`: the manifest, with no view consumed. 404 if unknown or not finalized. 410 with `{"status":"expired"}` if not active.
  - `GET /{slug}/raw` and `GET /{slug}/raw/{path...}`:
    - Consume a view, with `is_agent` set to true when the `User-Agent` doesn't contain `Mozilla`.
    - For `text/html` or any `image/svg+xml` file, redirect 302 to the content host URL instead.
    - Otherwise call `http.ServeContent` with the blob's `*os.File`, name and `created_at`. This gives Range and HEAD support.
    - `Content-Disposition: inline; filename*=UTF-8''…`
  - An inactive share gets 410 rendered with `gone.tmpl`. An unknown slug gets 404.
  - **An unfinalized share** (created, still uploading, `current_version == 0`):
    - The viewer returns 200 with `uploading.tmpl`: "Uploading…" plus `<meta http-equiv="refresh" content="3">`. No view is consumed.
    - `/{slug}.json` and `Accept: application/json` return 202 `{"status":"uploading"}`.
    - Raw returns 404.
- Produces, on the content host only: `GET /{slug}/{version}/{path...}` serves the file from that version, using `http.ServeContent` for Range support.
  - Every response, including 404, carries the CSP sandbox header. The one exception is `application/pdf` responses, which carry `Content-Security-Policy: default-src 'none'; object-src 'self'` instead, because the sandbox breaks the browser PDF viewer, and PDF JS doesn't get DOM or cookie access in browser viewers anyway.
  - Every response also carries `nosniff` and `Referrer-Policy: no-referrer`. There are no other routes. The content host does not consume a view, because the viewer page already did.

- [ ] **Step 1:** Failing tests:
  - `TestViewerHTMLUsesIframe`: the body contains `<iframe sandbox=` and `src="http://127.0.0.1:8790/`, and does **not** contain the raw share HTML.
  - `TestRawHTMLRedirectsToContentHost`: 302 with `Location` starting with ContentBase.
  - `TestContentHostCSP`: a request with `Host: 127.0.0.1:8790` gets the exact header `Content-Security-Policy: sandbox allow-scripts allow-popups allow-forms`. The same holds for an unknown path (404).
  - `TestPDFInlineViewer`: the viewer body contains `<iframe src="http://127.0.0.1:8790/` without `sandbox=`. The content-host response has `Content-Type: application/pdf` and does not carry the sandbox CSP.
  - `TestContentHostNoAPI`: `GET /v1/shares` on the content host gives 404.
  - `TestMarkdownViewerSanitized`: a share containing `<script>` renders a body without `<script>alert`.
  - `TestVideoRange`: `Range: bytes=0-1` gets 206 with `Content-Range: bytes 0-1/<size>` and a 2-byte body. HEAD gets 200 with `Content-Length` and `Accept-Ranges: bytes`.
  - `TestOnceViaViewer`: on a share with `max_views=1`, the first `GET /{slug}` gives 200 and the second gives 410.
  - `TestManifestDoesNotConsumeView`: 3× `GET /{slug}.json` on a once share, then `GET /{slug}` still gives 200.
  - `TestAcceptJSONOnSlug`: `Accept: application/json` gets `Content-Type: application/json` and a `kind` field.
  - `TestUploadingPage`: after create and before finalize, `GET /{slug}` gives 200 with a body containing `Uploading` and `http-equiv="refresh"`. `GET /{slug}.json` gives 202 with `{"status":"uploading"}`. After finalize, the viewer shows the content and `view_count` is 1, not counting the polls.
  - `TestExpiredManifest410`: the body is `{"status":"expired"}`.
- [ ] **Step 2:** FAIL → **Step 3:** implement → **Step 4:** `go test -race ./internal/server/` PASS.
- [ ] **Step 5:** Commit: `feat: public viewer, raw, manifest, sandboxed content host`.

### Task 8: `jsd` binary: serve, token admin, purge loop

**Files:**
- Create: `cmd/jsd/main.go`, `internal/server/purge.go`
- Test: `internal/server/purge_test.go`

**Interfaces:**
- Consumes: `store.PurgeCandidates`, `blob.Delete`
- Produces:
  - `server.Purge(ctx, st *store.Store, bl *blob.Store, now time.Time) (n int, err error)`, which uses a grace of 7×24h. `server.RunPurgeLoop(ctx, st, bl, every time.Duration)` defaults to hourly.
  - `jsd serve [--addr :8790] [--data DIR] [--base URL] [--content-base URL] [--max-file 5GB]`
  - `jsd token create --name NAME [--scopes shares:read,shares:write,comments:write]` prints the plaintext once. `jsd token ls`. `jsd token revoke ID`. These work directly on the DB, so a token can be created before any dashboard exists.
  - `GET /healthz` returns `ok`.

- [ ] **Step 1:** Failing test `TestPurgeDeletesAfterGrace`: a share expired 8 days ago gets its blob deleted from disk, and `n == 1`. A share expired 6 days ago keeps its blob.
- [ ] **Step 2:** FAIL → **Step 3:** implement (use cobra for `jsd` too) → **Step 4:** PASS.
- [ ] **Step 5:** Manual check: run `go run ./cmd/jsd token create --name dev --data /tmp/jsdev` and save the token, then `go run ./cmd/jsd serve --data /tmp/jsdev`. `curl localhost:8790/healthz` returns `ok`.
- [ ] **Step 6:** Commit: `feat: jsd binary with token admin and purge loop`.

### Task 9: API client + `js` CLI

**Files:**
- Create: `internal/api/client.go`, `internal/api/tus.go`, `internal/cli/{root,put,ls,info,read,expire,revive,rm,open,token}.go`, `internal/cli/config.go`, `cmd/js/main.go`
- Test: `internal/api/client_test.go` (against `server.New` in `httptest`), `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: the Task 5 and 7 routes, and `api` types
- Produces:
  - `api.NewClient(base, token string) *Client`
  - Client methods:
    - `(*Client).Put(ctx, PutOptions) (FinalizeResponse, error)`
    - `(*Client).List(ctx, store.ListFilter) ([]Manifest, error)`
    - `(*Client).Get(ctx, slug string) (Manifest, error)`
    - `(*Client).Expire / Revive (ctx, slug) (Manifest, error)`
    - `(*Client).Delete(ctx, slug) error`
    - `(*Client).Manifest(ctx, urlOrSlug string) (Manifest, error)`: public, no token. Sends `Accept: application/json`.
    - `(*Client).Raw(ctx, rawURL string) (io.ReadCloser, string /*mime*/, error)`
  - `type PutOptions struct { Files []LocalFile; Kind share.Kind; Title, TTL, Slug, Update string; MaxViews *int; Progress func(ProgressEvent) }`
  - `type LocalFile struct { Path string /*share path*/; Open func() (io.ReadSeekCloser, error); Size int64 }`
  - `type ProgressEvent struct { Phase string /*hash|created|upload|finalize|done|error*/; Path string; Bytes, Total int64; URL, Slug, Error string }`, serialized as NDJSON for `--progress=ndjson`. This is the contract with the M3 Mac app.
    - `created` is emitted right after `POST /v1/shares` returns and **carries the final URL before any bytes upload**. That is what lets ⌃⌘V paste instantly.
    - `error` is the last line on failure, and the exit code is non-zero.
  - `api.UploadTus(ctx, base, token string, f LocalFile, sha string, chunk int64, progress func(int64)) error`: on a network error it re-HEADs and resumes, with up to 5 retries and backoff.
    - It caches `sha → tus upload URL` in `~/.cache/justshare/uploads.json` (override with `$JS_CACHE_DIR`), so a re-run after a crash or `jsd` restart HEADs the cached URL and resumes. A 404 means start fresh.
    - The entry is removed on completion.
  - CLI commands and flags exactly as in spec §7:
    - `js [put] <path>|-`, with `--md`, `--kind`, `--title`, `--ttl`, `--views N`, `--once` (means `--views 1`), `--slug`, `--update SLUG`, `--clip`, `--no-copy`, `--progress=ndjson`
    - `js ls [--kind] [--status] [-q]`
    - `js info SLUG`
    - `js read URL|SLUG [--text|--raw] [--path P]`. Prints the manifest summary, then the content for text kinds, or writes it to stdout with `--raw`.
    - `js expire SLUG`, `js revive SLUG`, `js rm SLUG`, `js open SLUG`
    - `js token set` stores a pasted token in the Keychain
    - Global `--json` and `--server`
  - Config: token from `$JS_TOKEN`, then Keychain (service `justshare`, account = server host), then `~/.config/justshare/config.toml` (`server`, `token`).
  - `--clip`: on macOS, uses `osascript -e 'the clipboard as «class PNGf»'` for an image, otherwise `atotto/clipboard` text. Text is treated as markdown if it matches `(?m)^(#{1,6} |[-*] |\d+\. |```)`, otherwise as text.
  - After put, the URL is copied to the clipboard unless `--no-copy` is set, and the human output is `✓ <url>  (copied)`.

- [ ] **Step 1:** Failing tests:
  - `TestClientPutAndManifest`: Put a temp `r.md` gives a URL. `Manifest(url)` gives kind markdown and version 1.
  - `TestClientUpdateKeepsSlug`: `Put{Update: slug}` returns the same URL and version 2.
  - `TestClientResumeAfterDrop`: a test round-tripper fails the first PATCH after 10 bytes, and the upload still completes with the correct sha.
  - `TestClientResumesFromCache`: start an upload, abort after the first chunk (cancel the ctx), then call `Put` again with the same file. The server receives a HEAD on the cached URL and only the remaining bytes, and the cache entry is gone afterwards.
  - `TestManifestFromURLOrSlug`: both `"http://…/abc12345"` and `"abc12345"` resolve.
  - `TestCLIPutJSON`: run the root command with args `["put", path, "--json", "--no-copy", "--server", ts.URL]` and `JS_TOKEN` set. Stdout parses as `FinalizeResponse`.
  - `TestCLIProgressNDJSON`: every stdout line is valid JSON. A `created` line with a non-empty URL comes before the first `upload` line. The last line has `phase:"done"` and the same URL.
  - `TestCLIStdinMarkdown`: `js - --md` with stdin `# hi` gives kind markdown.
  - `TestCLIOnceSetsViews`: the created share has `max_views == 1`.
  - `TestLooksLikeMarkdown`: table test of the regex.
- [ ] **Step 2:** FAIL → **Step 3:** implement → **Step 4:** `go test -race ./...` PASS.
- [ ] **Step 5:** Commit: `feat: js CLI with resumable uploads, NDJSON progress, clipboard`.

### Task 10: Milestone verification (real run, no mocks)

**Files:**
- Create: `Makefile` (`test`, `build` → `dist/js`, `dist/jsd`, `run-dev`), `README.md` (dev quickstart)

- [ ] **Step 1:** `make test` passes with `go vet ./...` clean.
- [ ] **Step 2:** `make run-dev` (jsd on `/tmp/jsdev`). Create a token, then `export JS_TOKEN=…`.
- [ ] **Step 3:** Run `dist/js` with each of an HTML file, a Markdown file with code, tables and an embedded `<script>`, a PNG, a PDF, a docx, a 1 GB MP4 (`mkfile`, or a real clip), and a `.zip`. Open each link in a browser through the Playwright MCP. Expected: each renders, and the video seeks.
- [ ] **Step 4:** Security check. Share `probe.html` containing `<script>try{document.cookie='x=1';parent.postMessage(document.cookie+'|'+localStorage.length,'*')}catch(e){parent.postMessage('blocked:'+e.name,'*')}</script>`. Open it in the viewer and also directly at `http://127.0.0.1:8790/<slug>/1/probe.html`. Expected in both cases: `blocked:SecurityError` in the console. No cookie is set on `localhost`.
- [ ] **Step 5:** `dist/js notes.md --once` → the first open works and the second shows the 410 page. `dist/js expire`, then `revive`, works.
- [ ] **Step 6:** Kill `jsd` halfway through the 1 GB upload, restart it, and re-run the same `js` command. Expected: the upload resumes, without starting from 0, and finalizes.
- [ ] **Step 7:** `dist/js read <url> --text` from a shell with no `JS_TOKEN` prints the manifest summary and the markdown.
- [ ] **Step 8:** Commit: `chore: Makefile, README, M1 verified`.
