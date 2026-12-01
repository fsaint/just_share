# Collaborative Markdown shares: design

Date: 2026-11-30. Status: approved and built (see "As built" at the end).

## Intent

Felipe shares a Markdown document and wants the person who receives the link to be able to
change the text and leave comments, without an account. Afterwards he needs to see the result
two ways: with the changes marked up (change control) and as the clean, edited document.
Comments can be resolved.

## Goals

- A Markdown share can be made editable by anyone who has its link. It is opt-in per share.
- A recipient can edit the Markdown source in the browser and save it.
- A recipient can comment on a paragraph, reply, and resolve or reopen a thread.
- The page shows two views of the document: **Final** (rendered, as today) and **Changes**
  (what differs from the owner's last published text, deletions and additions marked).
- Every save is kept as a version with the name of whoever saved it. Any version can be restored.
- The edited document can be exported back as a Markdown file, from the page and from `js`.
- No authentication for recipients. They type a display name.

## Non-goals

- Accepting or rejecting individual changes (the Google Docs suggestion model).
- Live co-editing, cursors, presence.
- A rich-text (WYSIWYG) editor. Recipients edit Markdown source.
- Editing anything other than single-file Markdown shares.
- Notifying the owner of edits or comments.
- Mac app changes, posting comments from `js`, MCP tools. The endpoints below are usable by agents as they are.
- Verified identities. Names are whatever the person typed.

## Anti-goals

- A share that was not created with `--collab` must never become writable, and its page must
  keep today's policy of no scripts at all.
- Nothing a recipient types (document, name, comment) may run as script or inject markup on
  the main host. The document goes through the existing sanitizer; names and comments are
  shown as plain text.
- An edit must never destroy earlier content. Saves only add versions.

## Constraints (from the code today)

- Shares already have numbered versions (`share_versions`, `files`, content-addressed `blobs`);
  `store.AddVersion` adds one and moves `current_version`.
- Viewer pages are served with `default-src 'none'` and `form-action 'none'`
  (`internal/server/public.go`, `renderPage`). There is no JavaScript anywhere in `web/`.
- All `/v1/...` routes need a bearer token and check ownership. Public routes are `GET` only.
- A per-IP rate limiter exists (`internal/server/ratelimit.go`).
- Migrations are numbered SQL files in `internal/store/schema/`, applied in order.
- `docs/SPEC.md` planned comments for M4/M5 behind tokens (`/v1/shares/:id/comments`,
  scope `comments:write`). This design brings comments forward and makes them public for
  collab shares. SPEC.md is updated to match.

## Approaches considered

- **A. Compare saved versions (chosen).** Recipients edit the Markdown source in a text box;
  each save is a new version; the Changes view is a diff between two versions. Small, uses what
  the server already has, needs one small script and no editor library. Changes cannot be
  accepted one by one.
- **B. Suggestions, as in Google Docs.** Each change is a separate suggestion to accept or
  reject. Needs a rich-text editor library and a web build step the project does not have;
  several times the work; Markdown round-trips lose formatting.
- **C. Change marks inside the Markdown (CriticMarkup).** Portable, but recipients would type
  the marks by hand or we would need B's editor anyway.

Felipe picked A on 2026-11-30: seeing the changes is enough, and B can be layered on later.

## Design

### Turning it on

- `js notes.md --collab` creates an editable share. `CreateShareRequest` gains `collab bool`.
- `PATCH /v1/shares/{slug}` gains `collab *bool`; CLI: `js collab SLUG on|off`. Turning it off
  keeps versions and comments and shows them read-only.
- The server refuses `collab` (400) unless the share's kind is `markdown` with exactly one file,
  and refuses it together with a view limit (`--views`, `--once`). TTL is allowed.
- The manifest gains `"collab": true` and `"comments_url"` for collab shares.

### Data (migration `002_collab.sql`)

- `shares`: `collab INTEGER NOT NULL DEFAULT 0`, `baseline_version INTEGER` (nullable),
  `collab_floor INTEGER` (the current version at the moment collab was first turned on).
- `share_versions`: `author TEXT NOT NULL DEFAULT ''`, `origin TEXT NOT NULL DEFAULT 'owner'`
  (`owner` = published with a token, `link` = saved from the page).
- `comments(id, share_id, parent_id NULL, version, author, body, quote, created_at,
  resolved_at NULL, resolved_by NULL)`. `parent_id` set means a reply; replies are one level
  deep and only the root carries resolution. `quote` is the source text of the paragraph the
  thread is attached to ('' for a comment on the whole document).

**Baseline** is the version the Changes view compares against by default. It is the latest
version with `origin = 'owner'`; `baseline_version`, when set, overrides it. `js accept SLUG`
sets `baseline_version` to the current version ("I have taken these changes"), and publishing
a new owner version (`js notes.md --update SLUG`) clears it.

**History floor** (builder's call, made to avoid a disclosure): versions older than
`collab_floor` were never public, since today only the current version is reachable. History,
`?from=`/`?to=` and restore refuse anything below the floor. A share created with `--collab`
has floor 1.

**Publishing over recipient edits** (proposed, awaiting Felipe's answer): `--update` on a collab
share is refused with 409 when the current version has `origin = 'link'`, because the owner's
local file does not contain those edits and publishing it would bury them in history. The
message says how to proceed: `js read SLUG --text > notes.md` to take the edited text first, or
`--update SLUG --force` to publish anyway. The request carries `force bool` on
`POST /v1/shares/{slug}/versions`.

### Public endpoints (main host, no token, collab shares only)

All return 404 when the share is not collab, 410 when it is expired or deleted. Writes require
`Content-Type: application/json` (so another site cannot post with a plain form) and go through
a per-IP write limit using the existing limiter.

| Route | Body | Result |
|---|---|---|
| `POST /{slug}/edits` | `{base_version, author, body}` | 201 `{version}`; 409 `{current_version}` if `base_version` is not current; 200 with the current version if the text is unchanged |
| `POST /{slug}/restore` | `{version, author}` | 201; saves that version's text as a new version |
| `GET /{slug}/comments` | | all threads, oldest first |
| `POST /{slug}/comments` | `{author, body, quote?, parent_id?}` | 201 |
| `POST /{slug}/comments/{id}/resolve` | `{author}` | 200 |
| `POST /{slug}/comments/{id}/reopen` | `{author}` | 200 |

Limits: document 1 MB; comment 10,000 characters; author 1 to 60 characters, required;
at most 1,000 versions and 2,000 comments per share (409 past that). Anyone with the link may
resolve or reopen: there is no login to tell people apart.

### Owner moderation (builder's call)

`DELETE /v1/shares/{slug}/comments/{id}` (token, scope `shares:write`, owner only) removes a
comment and its replies; CLI: `js comment rm SLUG ID`, with `js comment ls SLUG` to find ids.
This keeps the `DELETE` that SPEC.md planned. Versions cannot be removed one by one in this
round: the owner's remedy for an unwanted version is to restore an earlier one, or delete the
share.

### The page

`GET /{slug}` for a collab share renders a new template, `collab.tmpl`, with this policy added
to today's: `script-src 'self'; connect-src 'self'`. One script, `/static/collab.js`, plain
JavaScript with no build step and no inline script. Non-collab shares are untouched.

```
┌──────────────────────────────────────────────────────────────────────┐
│ notes.md      [Final] [Changes]   v3 · Ana · 2 min ago   [Edit] [⬇]  │
├───────────────────────────────────────────────┬──────────────────────┤
│ # Launch plan                                 │ Comments (2 open)    │
│                                               │                      │
│ The launch is planned for ̶M̶a̶r̶c̶h̶ April,        │ Ana · "The launch…"  │
│ pending review.                          💬 1 │ Is April confirmed?  │
│                                               │  └ Felipe: yes       │
│ + A paragraph the recipient added.            │ [Reply] [Resolve]    │
│                                               │                      │
│ History: v3 Ana · v2 Ana · v1 owner [Restore] │ ☐ Show resolved      │
└───────────────────────────────────────────────┴──────────────────────┘
```

- **Final** (default, `?view=final`): the current version rendered by `render.Markdown`.
- **Changes** (`?view=changes`): baseline compared with current. `?from=N&to=M` compares any
  two versions; the history list links to each version's own changes. The diff is computed on
  the server from the Markdown source, by top-level block: unchanged blocks render normally;
  removed blocks render struck through on red; added blocks render on green; a block that was
  edited shows its source text with word-level `<del>`/`<ins>` marks instead of being rendered.
  When baseline and current are the same the view says "No changes".
- **Edit**: swaps the document for a text box holding the Markdown source, a name field
  (remembered in the browser's local storage) and Save / Cancel. On 409 it keeps the person's
  text and says someone else saved first, with a link to open the new version in another tab.
- **Comments**: each paragraph in the Final view has an "add comment" control; a thread is
  shown next to the paragraph whose source text equals its `quote`. If that text no longer
  exists in the version on screen, the thread stays in the side column with its quote shown
  ("on earlier text"). Resolved threads are hidden behind "Show resolved".
- With JavaScript off the page still shows both views, history and comments read-only (they
  are rendered by the server); only editing and commenting need the script.
- When collab is turned off the same page renders without Edit and comment controls.

### Export back to Markdown

The stored document is always the Markdown source itself: the editor edits it directly and
nothing is converted, so what comes back out is a normal `.md` file.

- The page's Download button saves the current version as `<original name>.md`.
- Each entry in the history list has its own download link (`GET /{slug}/versions/{n}/raw`,
  collab shares only, not below the history floor).
- `js read SLUG --text > notes.md` writes the current version to a local file, as today.

### What `js` and agents see

- `js read SLUG --text` and the raw URL return the current version, as today.
- `js ls` / `js info` show the `collab` flag through the manifest.

## Left to the builder

- The diff library and the rule for pairing a removed block with an added one as "edited"
  (`github.com/sergi/go-diff` is a reasonable choice for the word level).
- How Markdown source is split into top-level blocks (goldmark's AST gives source ranges).
- Exact write rate limit (around 30 writes a minute per IP), CSS, wording of messages.
- Whether the page loads comments through `GET /{slug}/comments` or has them rendered in.

## Testing

- Go tests in the style of `internal/server/*_test.go`: non-collab shares refuse every new
  route and keep the script-free policy; edit, conflict, unchanged-text and restore paths;
  limits; expired shares; comment, reply, resolve, reopen, owner delete; baseline rules; the
  history floor; per-version download; `--update` refused over link edits and allowed with force; diff output for
  added, removed and edited blocks; names and comments escaped in the page.
- `collab.js` has no test framework in this repo. It is checked by driving the page in a real
  browser against `make run-dev`: edit and save, conflict, comment, resolve, both views.

## Docs to update

`README.md` (new flag and commands), `docs/SPEC.md` (comments are public on collab shares;
schema), `docs/PLAN.md` (this lands ahead of M4/M5).

## As built

Differences from the text above, decided during the build and its review:

- **Publishing over recipient edits** is refused unless the owner has pulled the current text
  (`js pull SLUG FILE` writes it to their file and records the version they now hold) or passes
  `--force`. The check is repeated at finalize, so an edit that lands between the two steps of
  an upload is not buried. A first trial of the review loop showed that refusing until `--force`
  alone made the normal loop (read back, edit, publish) impossible without discarding the check.
- **Comment anchors.** A comment's `quote` must be a paragraph of the current version (409
  otherwise). The server keeps a hash of it (`anchor`) and a 90-character excerpt (`quote`),
  not the full text, so comments cannot be used to store copies of the document.
- **Comments sit in a side column** in document order, each with its excerpt and a link to its
  paragraph, which carries a count badge. They are not aligned vertically with the paragraph.
- **The name "owner" is reserved**: it is how versions published with the token are labelled.
- **Footnotes** are a block of their own at the end and cannot be commented on.
- **Raw HTML.** Each paragraph is rendered inside its own wrapper and made well formed, so
  raw HTML that opens on one paragraph and closes on a later one (`<details>`, a blank line,
  Markdown, `</details>`) does not wrap what is between them as it does on a normal share.
- **Diff cost is bounded.** A comparison that would be too expensive shows the affected blocks
  as removed and added instead of marking the words.
- **Restore** points the new version at the stored content of the old one; nothing is copied.
- **Purge** deletes a share's comments along with its content.
- Times on the page are in UTC.
