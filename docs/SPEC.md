# Just Share — Product & Technical Spec (v0.3)

## Decisions
| Date | Decision |
|---|---|
| 2026-11-06 | **Personal tool.** One owner account (Felipe), with optional invited users later. No plans, billing or signup. |
| 2026-11-06 | **Go CLI.** A single `js` binary is the CLI, the upload engine and the local MCP server (`js mcp`). The Mac app bundles it. |
| 2026-11-06 | **Direct download** of the Mac app (Developer ID + notarization + Sparkle). No App Store. |
| 2026-11-06 | **Public reads allowed.** Public shares' manifest, `.md` and raw endpoints need no token. |
| 2026-11-06 | **Domain**: `js.btv.pw` for links, viewer, dashboard and API. `jsu.btv.pw` for user content. |
| 2026-11-06 | **Shares never expire by default.** Expiry only happens when you ask for it (`--ttl`, `--views`, `--once`, `js expire`). |
| 2026-11-06 | **Plain MP4.** No transcoding service. |
| 2026-11-06 | **$0 running cost, hosted at home.** No cloud services that bill. Everything runs on a home machine behind the existing Cloudflare Tunnel. |
| 2026-11-06 | **Host: a Linux box / NAS at home, running systemd services.** It runs a static `jsd` binary and its own `cloudflared` tunnel (named `justshare`), separate from the MacBook's dev tunnel. Development happens on the MacBook. |
| 2026-11-06 | **⌃⌘C on plain text shares it as a page**: Markdown if it looks like Markdown, otherwise text. |
| 2026-11-06 | **Recording audio defaults to mic + system audio**, as two tracks. The toggles are remembered. |
| 2026-11-06 | **Default shortcuts ⌃⌘C / ⌃⌘V / ⌃⌘S / ⌃⌘R**, all remappable. |
| 2026-11-06 | **Paste before the upload finishes**: the link works immediately. Until the upload finalizes, the viewer shows an "Uploading…" page that refreshes itself into the content, and the manifest returns `202 {"status":"uploading"}`. |
| 2026-11-06 | **Screenshots are PNG at full Retina resolution.** |
| 2026-11-06 | **Photos: GPS metadata is stripped and the rest is kept.** This happens in the client (`js`) before hashing, so the sha256 covers the bytes actually published. |
| 2026-11-06 | **The Mac app is a parallel clipboard** (§2b). Images matter most, then whole files (PDF, docx, …). Region screenshots and region recordings with audio feed the same stack. Only deliberate gestures add items. Folders of HTML/CSS/JS are left to the CLI. |

## Context
Just Share is a "get a link for this thing, now" tool. From the macOS menu bar, the command line or the clipboard, you share an HTML page, a Markdown doc, an image or a video and get a URL to send. You can list, update and expire shares from the Mac app, the CLI or a web dashboard. Agents can publish shares and, given only a URL, read and review them.

Deliverables:
- **`jsd`**, a server running at home: API, viewer and dashboard.
- **`js`**, the Go CLI, which is also the local MCP server.
- **Just Share.app**, a macOS menu bar app.

---

## 1. Core concepts
- **Share**: one shareable unit at `https://js.btv.pw/<slug>`.
  - It holds one or more **files**, a **kind** (`html | markdown | image | video | document | file | bundle | text`, where `document` covers pdf, docx, xlsx, pptx, key, pages and numbers), an owner, an optional expiry policy and a visibility setting.
- **Slug**: 8 random base62 characters, so links can't be guessed. Custom slugs are optional (`--slug q3-report`).
- **Version**: re-sharing with `--update <slug>` replaces the content and keeps the URL. Old versions stay until you prune them. This is the key feature for iterating on reports.
- **Expiry**: off by default. When set, it can be any mix of an absolute time (`--ttl 24h`), a max view count (`--views 5`), burn-after-read (`--once`) or manual expiry.
  - Expired shares return a 410 page.
  - Their blobs are purged after a 7-day grace period, so an accidental expiry can be undone with `js revive <slug>` during that window.
- **Visibility**: `public` (anyone with the link), `password`, or `private` (owner only).

## 2. Features

### MVP (P0)
| Area | Feature |
|---|---|
| CLI | `js <file>` uploads, prints the URL and copies it to the clipboard. Kind is auto-detected from extension and MIME type. |
| CLI | `cat notes.md \| js --md` reads stdin. `js --clip` shares the clipboard. |
| CLI | `js ls`, `info`, `read`, `open`, `expire`, `rm`, plus `--json` everywhere. Flags: `--ttl`, `--views`, `--once`, `--password`, `--title`, `--slug`, `--update`. |
| Mac app | **Parallel clipboard**: copy-to-Just-Share, paste-link, region screenshot, region recording with audio, and the stack. See §2b. |
| Server | Token auth, resumable uploads, share CRUD, expiry enforcement, view counts. |
| Viewer | Renders by kind: sandboxed HTML; sanitized Markdown with syntax highlighting and light/dark theme; image viewer; `<video>` player for MP4 with HTTP Range support; **PDF inline** (the browser's own viewer); docx/xlsx preview rendered client-side, with a download button; download page for other files. OpenGraph tags and thumbnails so links preview in Slack, iMessage and WhatsApp. |
| Dashboard | Sign in, list and search, view counts, copy link, change expiry, delete, API tokens. |
| Agents | MCP server and agent-readable shares. See §2a. |

### 2b. Mac app: the parallel clipboard
**What it is.** A second clipboard that lives in the menu bar. The system ⌘C/⌘V is never touched. Just Share has its own gestures, and everything that enters it becomes a link. Nothing is collected automatically, because not everything should be uploaded.

**Ways in.** Every shortcut can be remapped. These are the defaults:
| Gesture | Default | What it takes |
|---|---|---|
| Copy to Just Share | ⌃⌘C | The current selection. The app sends a synthetic ⌘C to the frontmost app, reads the pasteboard, then **restores the previous system clipboard**. Priority order: file URLs (Finder selection, any type including PDF/docx) → image (PNG/TIFF/HEIC → PNG) → HTML → plain text (Markdown if it looks like it). This needs the Accessibility permission. |
| Screenshot region | ⌃⌘S | A crosshair overlay. Drag a rectangle and the PNG goes straight into the stack. Esc cancels. |
| Record region | ⌃⌘R | Drag a rectangle to start recording. The menu bar icon becomes a red ● with a timer, and clicking it (or ⌃⌘R again) stops. Output is H.264/AAC MP4 with `+faststart` (moov atom at the front). **Audio**: the microphone and system audio are separate toggles, both on by default and remembered between recordings. No length cap. |
| Drag onto the menu bar icon | none | Files or images. |

**Way out.**
| Gesture | Default | What it does |
|---|---|---|
| Paste link | ⌃⌘V | Types the *current* item's URL at the cursor. It saves the system clipboard, puts the URL on it, sends ⌘V, then restores the clipboard. The URL is known as soon as the share is created, before the upload finishes, so the paste is instant and the link works when the upload completes. |

**The stack** (menu bar dropdown):
- The 20 most recent items, each with a thumbnail, a title, upload progress or a ✓, and view count.
- Per item: copy link, open, expire, delete.
- **Clicking an item makes it current**, so ⌃⌘V pastes it.
- The newest item becomes current automatically.
- Upload failures show ⚠ with a retry option.
- The stack is backed by a local list plus `js ls --json`, so shares made from the CLI appear too.

**Feedback.** A small HUD near the cursor: "Copied to Just Share", then "Link ready ✓". There's a sound option. There's no notification per item, because the stack is the record.

**Engine.** All uploads go through the bundled `js put … --json --progress=ndjson`. Capture uses ScreenCaptureKit: `SCScreenshotManager` for stills, and `SCStream` + `AVAssetWriter` for recording. `SCStreamConfiguration.capturesAudio` provides system audio, and `AVCaptureDevice` the microphone, mixed as two tracks.

**Permissions.** Screen Recording, Microphone, and Accessibility (for the synthetic ⌘C/⌘V). Onboarding asks for each one only when you first use the feature that needs it.

**Left to the CLI**: folders of HTML/CSS/JS (`js ./site`).

### 2a. Agent interface (MCP + machine-readable shares)
Agents both **publish** and **consume** shares. The rule: **any share URL resolves to machine-readable metadata plus raw content.** An agent that only has a link can analyze what is behind it.

**From a bare URL** (plain HTTP, no MCP needed, no token needed for public shares):
- `GET /<slug>` with `Accept: application/json` returns the manifest. `GET /<slug>.json` is an alias.
- The HTML viewer includes `<link rel="alternate" type="application/json">` and a `Link:` header, so anything that fetched the HTML can find the manifest.
- `GET /<slug>/raw` returns the original bytes. `GET /<slug>/raw/<path>` returns one file of a bundle.
- `GET /<slug>.md` returns an LLM-friendly text rendering:
  - Markdown as-is.
  - HTML converted to Markdown.
  - An image as metadata plus its link.
  - A video as metadata plus a poster frame link.
- `GET /llms.txt` documents all of this.

**Manifest** (`/<slug>.json`):
```json
{
  "slug": "k7Qz2mPa", "url": "https://js.btv.pw/k7Qz2mPa",
  "kind": "html", "title": "Q3 report", "version": 3,
  "created_at": "...", "updated_at": "...", "expires_at": null, "status": "active",
  "owner": {"display_name": "Felipe"},
  "files": [
    {"path": "index.html", "mime": "text/html", "size": 48211, "sha256": "...",
     "raw_url": "https://js.btv.pw/k7Qz2mPa/raw/index.html"}
  ],
  "text_url": "https://js.btv.pw/k7Qz2mPa.md",
  "media": {"width": null, "height": null, "duration_s": null, "thumbnail_url": null},
  "comments_url": "https://js.btv.pw/k7Qz2mPa/comments"
}
```
- A password-protected share returns `401` with `{"status":"locked","unlock":"POST /<slug>/unlock"}`.
- An expired share returns `410` with `{"status":"expired"}` and no content.
- Fetching the manifest does not count as a view. Fetching raw content does, flagged `is_agent`, so `--once` and `--views` still hold.

**MCP server**: `js mcp` over stdio for local agents (`claude mcp add justshare -- js mcp`). `jsd` also serves a Streamable HTTP endpoint at `https://js.btv.pw/mcp` for cloud agents. Both expose the same tools.

| Tool | Purpose |
|---|---|
| `share_create` | Publish (`content` or local `path`, `kind`, `title`, `ttl`, `max_views`, `password`). Returns the URL and manifest. |
| `share_update` | Push a new version to an existing slug. |
| `share_get` | **Takes a URL or slug** and returns the manifest. Works for any public share. |
| `share_read` | Takes a URL or slug, plus an optional `path` and `format` (`raw`/`text`). Returns text inline (capped and paginated), images as MCP image content, and video as metadata plus a poster frame. |
| `share_list` | Your shares, filtered by `kind`, `status` or `q`. |
| `share_expire` / `share_delete` | Lifecycle. |
| `share_comment` / `share_comments` | **Review.** Comments can be general or anchored to `{path, line}`, `{x, y}` on an image, or `{t}` in a video. The owner sees them in the viewer. |

- Resources: `share://<slug>` and `share://<slug>/<path>`.
- Token scopes: `shares:read`, `shares:write`, `comments:write`.
- An optional Claude Code skill wraps it ("share this report", "review this link").

### v1 (P1)
- **Folder / static-site shares**: `js ./dist` uploads a folder and serves it as a mini site.
- **Watch mode**: `js watch report.html` re-uploads on save. The viewer live-reloads over SSE.
- **Finder integration**: Share Extension, a Services menu item, and right-click "Copy Just Share link".
- **Local ffmpeg** (free, on the home server) for video poster frames and duration. If the upload is a `.mov` with HEVC, the CLI can remux or convert to MP4 locally before uploading (`js demo.mov --mp4`).
- **Analytics**: views over time and referrer.
- **QR code** for any share.

### Later (P2)
- Text extraction for agents: OCR for images and local Whisper (`whisper.cpp`) transcripts for video. All local, $0.
- End-to-end encrypted shares, with the key in the URL `#fragment`.
- Collections (one link for several shares), an embeddable `<iframe>` snippet, an iOS share extension, a few invited users.
- Linux builds of `js` for servers and CI. Go makes this free.

## 3. Architecture (all at home, $0)

```
 Mac app (SwiftUI) ── runs ──► js (Go CLI) ─┐
 Local agents ── stdio ──► js mcp ──────────┤
 Cloud agents ── HTTPS MCP / plain HTTP ────┤
 Browsers ──────────────────────────────────┤
                                            ▼
                     Cloudflare (free plan, DNS + Tunnel)
                     js.btv.pw   jsu.btv.pw
                                            │  (existing cloudflared tunnel cce61bff…)
                                            ▼
                     home machine:  jsd (Go, one binary, :8790)
                       ├─ API /v1, MCP /mcp, tus uploads /v1/uploads
                       ├─ viewer + dashboard (embedded assets)
                       ├─ SQLite   ~/justshare/data/js.db
                       └─ blobs    ~/justshare/data/blobs/<sha256[0:2]>/<sha256>
```

### Key design decisions
1. **Isolate user content without buying a second domain.** User HTML is never served from `js.btv.pw`. It comes from `jsu.btv.pw` with these protections:
   - The response header `Content-Security-Policy: sandbox allow-scripts allow-popups allow-forms` gives the document an **opaque origin**, even when someone opens `jsu.btv.pw` directly. Its scripts can't read or set cookies, use storage, or make same-origin requests to anything.
   - The viewer on `js.btv.pw` also frames it with a matching `<iframe sandbox>`.
   - Dashboard session cookies use the `__Host-` prefix: host-only, `Secure`, `SameSite=Strict`. A sibling subdomain can't overwrite them.
   - Rule for btv.pw: no app on the domain should set `Domain=.btv.pw` cookies. Check `reins-dev` and `anchorsite-portal` once.
2. **Uploads go to `jsd` over the tus protocol** (resumable, chunked, using `tusd` as a Go library). Large videos survive network drops and laptop sleep.
   - Cloudflare's free plan caps a single request body at **100 MB**. tus chunks of about 50 MB stay under that.
   - Blobs are stored content-addressed by sha256, so re-uploading identical files costs nothing.
3. **Expiry is enforced on every read.** Views are decremented atomically in SQLite. A goroutine ticker purges expired blobs after the grace period.
4. **The Go `js` binary is the only client engine.** It handles the API, tus upload, type detection and MCP.
   - The Mac app bundles a universal `js`, symlinks it to `/usr/local/bin/js`, and runs `js put <path> --json --progress=ndjson`. The NDJSON progress lines are the contract between app and CLI.
   - The app handles clipboard capture (NSPasteboard), writes the content to a temp file and passes `--kind`.
   - The token lives in the macOS Keychain (service `justshare`, via `zalando/go-keyring`), with `~/.config/justshare/config.toml` or `JS_TOKEN` as fallbacks.
5. **Server and CLI share one Go module**, so API types, the manifest struct and the MCP tool definitions are written once.

### Hosting notes
- **Host**: a Linux box / NAS at home running two **systemd** services:
  - `jsd.service`: the static `jsd` binary (`GOOS=linux`), running as user `justshare` with `--data /var/lib/justshare`, `Restart=always`, plus hardening (`ProtectSystem=strict`, `ReadWritePaths=/var/lib/justshare`, `NoNewPrivileges=yes`).
  - `cloudflared.service`: a **new tunnel `justshare`** on that box. It is separate from the MacBook's dev tunnel `cce61bff…`, which keeps serving `reins-dev` and the anchorsite apps. Its ingress:
  ```yaml
  - hostname: js.btv.pw
    service: http://localhost:8790
  - hostname: jsu.btv.pw
    service: http://localhost:8790
  - service: http_status:404
  ```
  Then run `cloudflared tunnel route dns justshare js.btv.pw` and the same for `jsu.btv.pw`. TLS, DDoS protection and hiding the home IP all come free.
- **Development** happens on the MacBook against `http://localhost:8790`. Deploy is `scp dist/jsd-linux` plus `systemctl restart jsd`, wrapped in `make deploy HOST=…`.
- **⚠️ Video and Cloudflare**: Cloudflare's self-serve terms discourage serving large amounts of video through the proxy unless you use their paid products. For a personal tool sending occasional clips this is very unlikely to matter, but you should know about it. If it ever does, the $0 fallback is to serve `jsu.btv.pw` as a DNS-only (grey-cloud) record with a router port-forward to `jsd`, with Let's Encrypt via `autocert` and DDNS through the Cloudflare API. That exposes the home IP for that hostname only.
- **Home upload bandwidth** limits how fast viewers can stream video. Plain MP4 with Range support, `preload="metadata"` and `+faststart` (moov atom at the front, which `js --mp4` ensures) keeps playback start quick.
- **Backups ($0)**: a nightly systemd timer runs `sqlite3 js.db ".backup"` plus `rsync` of `blobs/` to a second disk or the NAS's own snapshot or backup feature.
- **Health**: `GET /healthz`. An optional Uptime Kuma or healthchecks.io free check.

## 4. Technology

| Layer | Choice | Why |
|---|---|---|
| Server | **Go 1.23+, one binary `jsd`**: `net/http` (1.22 routing) or `chi`. HTML viewer with `html/template`. | Same language as the CLI, low memory, easy to run under systemd. |
| DB | **SQLite** via `modernc.org/sqlite` (pure Go, no cgo), WAL mode. `sqlc` for queries, `goose` for migrations. | Zero ops, more than enough for one user. |
| Blob storage | Local filesystem, content-addressed. `http.ServeContent` for Range requests and video seeking. | $0, fast, simple to back up. |
| Uploads | **`tusd`** (Go library) mounted at `/v1/uploads`. The CLI uses `go-tus` or a small hand-written client. | Resumable, and works under Cloudflare's 100 MB body cap. |
| Markdown | **goldmark** (GFM, footnotes) + **chroma** for highlighting + **bluemonday** to sanitize. Mermaid and KaTeX loaded client-side when the doc uses them. | Pure Go, safe output. |
| HTML → MD (for agents) | `JohannesKaufmann/html-to-markdown` | Feeds `/<slug>.md`. |
| Images | Go `image` + `disintegration/imaging` for thumbnails and OG images. EXIF/GPS stripped on upload, on by default, to avoid leaking your location. | Privacy and previews. |
| Video | Plain MP4 served as-is. v1 adds local `ffmpeg` (already installed) for poster frames, duration and `+faststart`. | $0. |
| Dashboard | Small **React + Vite** SPA, or **htmx** + Go templates. Built assets are embedded in `jsd` with `go:embed`. | One binary to deploy. htmx is less to maintain for a personal tool. |
| Auth | **Passkeys** (`go-webauthn/webauthn`) for the dashboard. `js login` uses a device-code flow you approve in the dashboard. Scoped API tokens are stored as sha256 hashes. | No passwords, no third parties. |
| MCP | `modelcontextprotocol/go-sdk`: stdio in `js mcp`, Streamable HTTP in `jsd` at `/mcp`. | One tool definition, two transports. |
| CLI | Go: `cobra`, `lipgloss`, `zalando/go-keyring`, `fsnotify` (watch), `atotto/clipboard` plus `osascript` for clipboard images. | One static binary. |
| Mac app | SwiftUI `MenuBarExtra`, `KeyboardShortcuts`, `LaunchAtLogin`, Sparkle 2. Developer ID signed, notarized DMG, optional Homebrew cask. ScreenCaptureKit in v1. | Native and small. The Developer ID itself is the one existing cost, which you already pay for other apps. |
| Releases | **GoReleaser**: macOS universal binary (notarized), Linux builds, a Homebrew tap in a GitHub repo. Sparkle appcast hosted by `jsd` itself at `js.btv.pw/appcast.xml`. | $0. |
| Safety | Rate limits on public endpoints (`golang.org/x/time/rate`), a configurable per-file cap (default 5 GB), `X-Robots-Tag: noindex` on all shares, Cloudflare free WAF rules. | Links are public even though the tool is personal. |

## 5. Data model (SQLite)
- `users(id, email, name, role[owner|member], created_at)`
- `passkeys(id, user_id, credential_id, public_key, sign_count, created_at)`
- `api_tokens(id, user_id, name, hash, scopes, last_used_at, revoked_at)`
- `device_codes(code, user_code, token_id, expires_at, approved_at)`
- `shares(id, slug, user_id, kind, title, visibility, password_hash, expires_at NULL, max_views NULL, view_count, current_version, created_at, expired_at, deleted_at)`
- `share_versions(id, share_id, version, created_at)`
- `files(id, share_version_id, path, mime, size, sha256, width, height, duration_s)`
- `blobs(sha256, size, refcount, created_at)`: a blob is deleted when its refcount reaches 0 and the grace period has passed.
- `views(id, share_id, ts, referrer, is_agent)`
- `comments(id, share_id, parent_id, version, author, body, quote, created_at, resolved_at, resolved_by)`. As built for collaborative Markdown (2026-11-30): authors are typed names, a thread attaches to a paragraph by its source text (`quote`), replies are one level deep. Token authors and `{path, line}` / `{x, y}` / `{t}` anchors are still to come.
- `shares` also has `collab`, `baseline_version`, `collab_floor`; `share_versions` has `author` and `origin` (`owner` or `link`).

## 6. API sketch (`https://js.btv.pw/v1`, bearer token)
- `POST /shares` with `{kind, title, files:[{path,size,mime,sha256}], ttl?, max_views?, password?, slug?}` returns `{share_id, slug, uploads:[{path, tus_url | "exists"}]}`. If the server already has a file's sha256, that file isn't uploaded again.
- `POST /shares/:id/finalize` returns `{url, manifest}`.
- `POST /shares/:id/versions` adds a new version at the same URL.
- `GET /shares?cursor&q&kind&status` · `GET /shares/:id` · `PATCH /shares/:id` · `POST /shares/:id/expire` · `POST /shares/:id/revive` · `DELETE /shares/:id`
- `/v1/uploads/*`: tus endpoints
- `POST /auth/device` · `POST /auth/device/approve` · `GET/POST/DELETE /tokens`
- Collaborative Markdown shares (public, no token, main host): `POST /:slug/edits`, `POST /:slug/restore`, `GET/POST /:slug/comments`, `POST /:slug/comments/:id/resolve|reopen`, `GET /:slug/versions/:n/raw`. Owner: `POST /v1/shares/:slug/accept`, `DELETE /v1/shares/:slug/comments/:id`, and `collab` on create and `PATCH`. See [`superpowers/specs/2026-11-30-collab-markdown-design.md`](superpowers/specs/2026-11-30-collab-markdown-design.md).
- Still planned: token-authenticated comments on other kinds of share.
- Public on `js.btv.pw`: `GET /<slug>`, `/<slug>.json`, `/<slug>.md`, `/<slug>/raw[/<path>]` (which redirects to `jsu.btv.pw` for HTML), `POST /<slug>/unlock`, `/llms.txt`, `/healthz`
- `jsu.btv.pw`: `GET /<slug>/<version>/<path>`, served with the CSP sandbox header. Nothing else is served on that host.

## 7. CLI UX
```
$ js report.html
✓ https://js.btv.pw/k7Qz2mPa  (copied)

$ js demo.mov --mp4 --ttl 48h --password
$ pbpaste | js --md --title "Meeting notes"
$ js --clip --once
$ js ./dist --update k7Qz2mPa
$ js ls --json | jq '.[] | select(.views > 10)'
$ js read https://js.btv.pw/k7Qz2mPa --text
$ js expire k7Qz2mPa
$ js login
$ js mcp
```
**Commands**: `put` (the default when you pass a path), `ls`, `info`, `read`, `open`, `expire`, `revive`, `rm`, `watch`, `comment`, `login`, `logout`, `token create|ls|revoke`, `mcp`, `version`. **Global flags**: `--json`, `--server` (default `https://js.btv.pw`, or `http://localhost:8790` for development).

## 8. Repo layout (proposed)
```
just_share/
  go.mod                  # one module for server and CLI
  cmd/js/                 # CLI + `js mcp`
  cmd/jsd/                # server
  internal/api/           # shared types, manifest, client
  internal/mcp/           # tool definitions (used by both transports)
  internal/store/         # sqlite (sqlc) + blob store
  internal/render/        # markdown, html→md, thumbnails
  web/                    # dashboard + viewer templates/assets (go:embed)
  macos/JustShare/        # Xcode project, bundles ./dist/js
  deploy/                 # systemd units, cloudflared config, backup timer
  docs/SPEC.md
```

## 9. Non-functional targets
- Command to link in under 1s for files under 5 MB on the home LAN, and about 2s remotely.
- Resumable uploads up to the cap (default 5 GB).
- Expired content is unreachable immediately and purged after a 7-day grace period.
- Running cost: **$0** (the domain and Apple Developer account are already paid for).

## 10. Open questions
1. ~~Which machine~~: decided as the Linux box / NAS with systemd. Its distro and architecture (amd64 or arm64) are still needed for the M2 build target.
2. ~~Dashboard stack~~: decided as htmx + Go templates.

## 11. Milestones and how to verify each
1. **M1 Server + CLI**: `jsd` on localhost, `js report.html` returns a working link, and `--ttl 1m` returns 410 after expiry. Security check: script in a shared HTML file reads `document.cookie` and `localStorage` and gets an exception/empty, both inside the iframe and when `jsu.btv.pw/...` is opened directly.
2. **M2 Public via tunnel**: add the ingress rules, then from a phone on cellular open an HTML, a Markdown, an image and a 1 GB MP4 share. Seeking the video works. Kill Wi-Fi in the middle of a large upload and confirm it resumes.
3. **M3 Mac app (parallel clipboard)**:
   - Select an image in Safari, press ⌃⌘C, then ⌃⌘V in Slack: the URL is pasted and the system clipboard still holds what it held before.
   - In Finder, select a PDF and a docx, press ⌃⌘C: two items appear in the stack.
   - ⌃⌘S on a region gives a link.
   - ⌃⌘R a 20 s clip with a narrated mic and a YouTube tab playing: the MP4 has both audio tracks and plays and seeks on an iPhone.
   - Test on a clean user account with a notarized build.
4. **M4 Agent interface**: give Claude Code only a URL. `share_get` → `share_read` returns the content, `share_comment` posts, and the comment appears in the viewer. `curl -H 'Accept: application/json'` returns the manifest.
5. **M5 Viewer polish + dashboard**: OG previews render in Slack and iMessage, docx/xlsx previews work, and expire/delete/revive work from the dashboard with passkey login.
6. **M6 v1**: folders, watch mode, ffmpeg posters, `--mp4`, Finder extension.
