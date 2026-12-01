# Just Share — Development Plan (Roadmap)

Spec: [`docs/SPEC.md`](SPEC.md) (v0.3 + §2b parallel clipboard). Each milestone gets its own detailed task-by-task plan in `docs/superpowers/plans/` when we start it. Each milestone ends with working software you can use.

Decisions affecting the order:
- **Dashboard stack**: htmx + Go templates.
- **The Mac app moves up to M3**, because the parallel clipboard is the main way the product gets used. It needs only `js` and a token from `jsd token create`, not the dashboard.
- **Host machine**: a Linux box / NAS with systemd (decided). Development happens on the MacBook.

| # | Milestone | Delivers | Detailed plan | Depends on |
|---|---|---|---|---|
| M1 | **Server + CLI core (local)** | `jsd` on localhost and the `js` CLI: put / ls / info / read / expire / revive / rm. Viewer for html / markdown / image / video / **document (PDF inline)** / file. Sandboxed content host, JSON manifest, resumable tus uploads, expiry and purge, token auth. NDJSON progress with an early `created` event, which carries the URL before the upload finishes. | [`2026-11-06-m1-server-cli-core.md`](superpowers/plans/2026-11-06-m1-server-cli-core.md) | none |
| M2 | **Public at home** (code done 2026-11-10; go-live waits on the box) | Linux box with systemd: `jsd.service`, a new `justshare` cloudflared tunnel for `js.btv.pw` and `jsu.btv.pw`, a backup timer, `make deploy`. Rate limits, `noindex`, client-side GPS stripping in `js` (before hashing), OG tags and thumbnails. | [`2026-11-10-m2-public-at-home.md`](superpowers/plans/2026-11-10-m2-public-at-home.md) | M1 |
| M3a | **Mac app: parallel clipboard** (code done 2026-11-11; hands-on test pending) | Menu bar app bundling universal `js`. ⌃⌘C copy-to-Just-Share, which restores the system clipboard afterwards. ⌃⌘V paste-link. ⌃⌘S region screenshot. Drag onto the icon. The stack (thumbnails, progress, current item, expire/delete). HUD. Permission prompts on first use. Remappable shortcuts. | [`2026-11-11-m3a-mac-app-clipboard.md`](superpowers/plans/2026-11-11-m3a-mac-app-clipboard.md) | M1 (M2 for links usable outside the LAN) |
| M3b | **Mac app: recording and distribution** | ⌃⌘R region recording with mic and system audio to MP4. LaunchAtLogin, the `/usr/local/bin/js` symlink, Sparkle, notarized DMG, GoReleaser for `js`. | written at start | M3a |
| M3c | **Collaborative Markdown** (code done 2026-11-30) | `js notes.md --collab`: anyone with the link edits the Markdown and comments, no login. Final and Changes views, version history with restore and `.md` download, comments with replies and resolve. `js collab`, `js accept`, `js comment ls/rm`. Brings the M4/M5 comments forward for Markdown shares. | [`2026-11-30-collab-markdown.md`](superpowers/plans/2026-11-30-collab-markdown.md), design in [`specs/`](superpowers/specs/2026-11-30-collab-markdown-design.md) | M1 |
| M4 | **Agent interface** | `/<slug>.md`, `/llms.txt`, comments API, `js comment`, `js mcp` (stdio) and `/mcp` (HTTP), Claude Code skill. | written at start | M1 |
| M5 | **Viewer polish + dashboard + auth** | Passkeys, htmx dashboard, device-code `js login`, password shares, comments in the viewer, client-side docx/xlsx preview. | written at start | M1, M4 |
| M6 | **v1** | Folder/bundle shares, `js watch` + SSE live-reload, ffmpeg poster frames, `--mp4`, Finder Share Extension, analytics, QR. | written at start | M1–M5 |
| M7 | **P2** | OCR and whisper.cpp transcripts, E2E-encrypted shares, collections, embeds, Linux `js`. | written at start | M6 |

## Working agreements
- One Go module, `github.com/fsaint/justshare`. Go 1.26. Pure-Go SQLite (`modernc.org/sqlite`).
- TDD with `testing` + `httptest`. `go test ./...` passes before every commit.
- Small commits on `main` for M1. A feature branch per milestone from M2 on.
- Each milestone ends with its verify checklist from spec §11, run for real.
