# Collaborative Markdown Shares Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Markdown share created with `--collab` can be edited and commented on by anyone with the link, shows a Final and a Changes view, and exports back to `.md`.

**Architecture:** Every save from the page is a new share version (`origin = 'link'`), stored through the existing blob and version tables. The Changes view is a server-side block diff between two versions. Comments live in a new table and attach to a paragraph by its source text. One small script (`/static/collab.js`) posts JSON and reloads; everything is rendered by the server.

**Tech Stack:** Go 1.26, SQLite (modernc), goldmark + bluemonday, cobra, plain JavaScript. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-11-30-collab-markdown-design.md`

## Global Constraints

- Non-collab shares: every new public route returns 404 and the page keeps `default-src 'none'` with no `script-src`.
- Collab only for kind `markdown` with exactly one file, and never with a view limit.
- Limits: document 1 MB; comment 10,000 characters; author 1 to 60 characters; 1,000 versions and 2,000 comments per share (409 past that).
- Writes need `Content-Type: application/json`; 404 if not collab, 410 if expired.
- History, diff, restore and per-version download refuse versions below `collab_floor`.
- Names and comments are rendered as plain text; the document goes through `render`'s sanitizer.
- `--update` on a collab share whose current version has `origin = 'link'` is refused (409) unless `force` is set.
- Run `make test` (vet + race) before each commit.

## Review Focus

1. A document with footnotes, reference-style links or a fenced code block: Final must render as it does on a normal share. Test in Task 2 (`TestBlocksRenderLikeWhole`).
2. Windows line endings or no trailing newline in an edit: the diff must not mark every block changed for whitespace alone. Test in Task 2 (`TestDiffIgnoresTrailingWhitespace`).
3. A name or comment containing `<script>`: must appear escaped. Test in Task 3 (`TestCollabEscapesNamesAndComments`).
4. Two saves from the same base version: the second gets 409 and no version is lost. Test in Task 3 (`TestCollabEditConflict`).
5. Collab turned on for a share that already has several versions: older text is not reachable. Test in Task 3 (`TestCollabHistoryFloor`).

---

### Task 1: Store

**Files:** Create `internal/store/schema/002_collab.sql`, `internal/store/collab.go`, `internal/store/collab_test.go`. Modify `internal/store/shares.go`.

**Interfaces (produces):**

```go
// Share gains: Collab bool; BaselineVersion, CollabFloor *int
// NewShare gains: Collab bool            (floor = 1 when set)
var ErrConflict = errors.New("version conflict")
type Version struct { N int; Author, Origin string; CreatedAt time.Time }
type Comment struct { ID int64; ParentID *int64; Version int; Author, Body, Quote string
	CreatedAt time.Time; ResolvedAt *time.Time; ResolvedBy string }

func (s *Store) AddVersion(ctx, shareID, files) (int, error)                       // owner; clears baseline_version
func (s *Store) AddLinkVersion(ctx, shareID int64, base int, files []File, author string) (int, error) // ErrConflict if current != base
func (s *Store) Versions(ctx, shareID int64) ([]Version, error)                    // ascending
func (s *Store) SetCollab(ctx, shareID int64, on bool) error                       // sets floor = max(current,1) the first time
func (s *Store) SetBaseline(ctx, shareID int64, v *int) error
func (s *Store) AddComment(ctx, shareID int64, c Comment) (Comment, error)         // ErrNotFound if parent is not a root of this share
func (s *Store) Comments(ctx, shareID int64) ([]Comment, error)                    // oldest first
func (s *Store) CountComments(ctx, shareID int64) (int, error)
func (s *Store) ResolveComment(ctx, shareID, id int64, by string, at *time.Time) error // at nil reopens; roots only
func (s *Store) DeleteComment(ctx, shareID, id int64) error                        // with replies
```

- [ ] Tests: migration applies to an existing v1 database; `AddLinkVersion` conflict; owner version clears baseline; floor set once; comment reply/resolve/reopen/delete rules.
- [ ] Implement, `go test ./internal/store/`, commit.

### Task 2: Blocks and diff

**Files:** Create `internal/render/blocks.go`, `internal/render/diff.go`, tests beside them.

**Interfaces (produces):**

```go
type Block struct { Source string; HTML template.HTML }   // Sources concatenate to the input exactly
func Blocks(src []byte) ([]Block, error)                  // one per top-level Markdown node, parsed once
func Key(source string) string                            // strings.TrimSpace with \r\n → \n: the comment quote
type DiffBlock struct { Op string; HTML template.HTML }   // Op: same | add | del | edit
func Diff(old, new []byte) ([]DiffBlock, error)
```

Blocks: parse the whole document once, render each top-level node with the same renderer and sanitize it. A node's start is the line start of its earliest text; a node with no position, or one that would not move forward, is merged into the previous block. Diff: LCS over block keys (common prefix and suffix trimmed first; fall back to all-removed/all-added past 4M cells); a removed run followed by an added run is paired in order as `edit` when the two share at least 40% of their words; `edit` HTML is the escaped source with word-level `<del>`/`<ins>`.

- [ ] Tests: `TestBlocksConcatenate`, `TestBlocksRenderLikeWhole` (footnote, reference link, fenced code), `TestDiffAddDelEdit`, `TestDiffIgnoresTrailingWhitespace`, `TestDiffNoChanges`, edit HTML escapes `<`.
- [ ] Implement, test, commit.

### Task 3: Server

**Files:** Create `internal/server/collab.go`, `internal/server/collab_test.go`, `web/templates/collab.tmpl`, `web/static/collab.js`. Modify `internal/server/{server,public,api_shares,ratelimit}.go`, `internal/api/{types,manifest}.go`, `web/embed.go`, `web/static/viewer.css`, `web/templates/layout.tmpl`.

**Interfaces (produces):** routes exactly as in the spec's tables, plus `POST /v1/shares/{slug}/accept` and `GET /{slug}/versions/{n}/raw`. `api.CreateShareRequest` gains `Collab bool`, `Force bool`; `api.UpdateShareRequest` gains `Collab *bool`; `api.Manifest` gains `Collab bool` and `CommentsURL string` (both omitempty); `api.Comment` mirrors `store.Comment` in JSON (`id, parent_id, version, author, body, quote, created_at, resolved_at, resolved_by`).

Page: a share with `CollabFloor != nil` renders `collab`; scripts and `script-src 'self'; connect-src 'self'` only while `Collab` is on and the share is active. Baseline = `BaselineVersion`, else the latest owner version, never below the floor.

- [ ] Tests: the five in Review Focus that belong here, plus non-collab 404s and CSP, create/patch validation, unchanged-text 200, restore, limits (413/400/409), expired 410, wrong content type 415, comment reply/resolve/reopen/owner delete, baseline and accept, `--update` refused then forced, per-version download.
- [ ] Implement, `make test`, commit.

### Task 4: CLI

**Files:** Modify `internal/cli/{put,cmds,root}.go`, `internal/api/client.go`, `internal/cli/cli_test.go`.

`--collab`, `--force` on put; `js collab SLUG on|off`; `js accept SLUG`; `js comment ls SLUG`; `js comment rm SLUG ID`. Client methods: `SetCollab`, `Accept`, `Comments`, `DeleteComment`.

- [ ] Tests: `TestCLICollabFlow` (create with `--collab`, edit through the public route, `--update` fails with the pull hint, `--force` works, `accept`, `comment ls/rm`).
- [ ] Implement, test, commit.

### Task 5: Browser check and docs

- [ ] Drive the page in a real browser against a dev server: edit and save, conflict, comment, reply, resolve, both views, restore, download.
- [ ] Update `README.md`, `docs/SPEC.md`, `docs/PLAN.md`. Commit.
