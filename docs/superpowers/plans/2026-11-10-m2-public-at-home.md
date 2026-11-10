# M2 Public at Home Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `jsd` safe and pleasant to run publicly at `js.btv.pw` / `jsu.btv.pw` from the home Linux box. That means rate limits behind Cloudflare, GPS stripped from photos in the client, link previews (OG tags and thumbnails), backups, and a repeatable systemd deploy.

**Architecture:**
- Behind the tunnel, `cloudflared` on the same box is the only client `jsd` sees. The real client IP comes from `CF-Connecting-IP`, which is trusted only when the connection itself comes from loopback and `--trust-cf` is set.
- One middleware wraps the whole handler with per-IP token buckets.
- GPS stripping is a pure byte-level function. It edits EXIF/XMP in place and keeps the file length, so `js` hashes exactly what it publishes.
- Thumbnails are generated lazily and cached on disk next to the blobs.
- Deploy is plain files in `deploy/` plus `make` targets.

**Tech Stack:** Go 1.26, `golang.org/x/time/rate`, `golang.org/x/image` (draw and webp), systemd, cloudflared.

**Spec:** `docs/SPEC.md` (v0.3: §3 hosting, §4 technology table "Images" and "Safety" rows, decisions 2026-11-06) and `docs/PLAN.md` (M2 row).

## Global Constraints
- Host: "a Linux box / NAS at home, running systemd services… a static `jsd` binary and its own `cloudflared` tunnel (named `justshare`), separate from the MacBook's dev tunnel."
- The MacBook tunnel `cce61bff…` and `~/.cloudflared/config.yml` must not be modified.
- "Photos: GPS metadata is stripped and the rest is kept. This happens in the client (`js`) before hashing, so the sha256 covers the bytes actually published."
- "Rate limits on public endpoints (`golang.org/x/time/rate`)… `X-Robots-Tag: noindex` on all shares."
- Deploy: "`scp dist/jsd-linux` plus `systemctl restart jsd`, wrapped in `make deploy HOST=…`."
- Backups: nightly systemd timer; the DB snapshot plus the blobs go to a second location.
- $0 running cost. No new paid services.
- The architecture (amd64 or arm64) is still unknown. Every build and deploy target takes `GOARCH` (default amd64).
- `CGO_ENABLED=0` static binaries.

## Review Focus
1. **Spoofed `CF-Connecting-IP`:** a direct (non-loopback) client sending the header must be limited by its socket IP. → Task 1 test `TestClientIPIgnoresHeaderFromNonLoopback`.
2. **Video scrubbing:** a single viewer's Range requests (dozens per minute) must not hit 429. → Task 1 test `TestRateLimitAllowsVideoScrubBurst` (60 requests in a burst pass).
3. **Malformed or truncated EXIF:** the photo must still be shared unchanged, never crash `js` or fail the share. → Task 2 test `TestStripGPSTruncatedExifUnchanged`.
4. **Decompression-bomb images:** a 20000×20000 PNG must not be decoded for a thumbnail. → Task 3 test `TestThumbnailRefusesHugeImage`.
5. **View-limited or expired shares leaking through previews:** they must not expose `og:image` or `/thumb.jpg`. → Task 3 tests `TestThumbNotServedForLimitedShare` and `TestThumbGoneAfterExpire`.

---

### Task 1: Client IP, rate limits, `--trust-cf`

**Files:**
- Create: `internal/server/ratelimit.go`, `internal/server/ratelimit_test.go`
- Modify: `internal/server/server.go` (Config fields, wrap in `ServeHTTP`), `internal/server/auth.go` (count auth failures), `cmd/jsd/main.go` (flags)

**Interfaces:**
- Produces: `Config.TrustCF bool`, `Config.Limits Limits`, `type Limits struct{ PerSec float64; Burst int; AuthFailPerMin float64; AuthFailBurst int }`, `DefaultLimits = Limits{PerSec: 20, Burst: 120, AuthFailPerMin: 10, AuthFailBurst: 10}`, `func clientIP(r *http.Request, trustCF bool) string`, `type ipLimiter` with `allow(ip string) bool` and idle eviction after 10 min.
- A zero `Limits` means `DefaultLimits`. `Limits{PerSec: -1}` disables limiting, which existing tests use so they don't flake.

- [ ] **Step 1: Write the failing tests** in `ratelimit_test.go`:
  - `TestClientIPTrustsCFFromLoopback`: RemoteAddr `127.0.0.1:5555` with header `CF-Connecting-IP: 203.0.113.9` and trustCF → `203.0.113.9`.
  - `TestClientIPIgnoresHeaderFromNonLoopback`: RemoteAddr `198.51.100.7:1` with the same header → `198.51.100.7`. Also trustCF=false with loopback → `127.0.0.1`.
  - `TestRateLimitReturns429`: env with `Limits{PerSec: 1, Burst: 3}`. 4 GETs of `/healthz` → the 4th is 429 with a `Retry-After` header.
  - `TestRateLimitAllowsVideoScrubBurst`: `DefaultLimits`, 60 rapid GETs of a share's raw URL → none is 429.
  - `TestAuthFailuresLimited`: 11 requests with a bad bearer token → the 11th is 429 even with a valid token afterwards from the same IP. A valid token from another IP still works.
- [ ] **Step 2:** `go test ./internal/server -run 'ClientIP|RateLimit|AuthFail'` → FAIL (undefined).
- [ ] **Step 3: Implement.** Wrap at the top of `server.ServeHTTP` so the content host is covered too.
  - The auth-failure bucket is separate. It is charged in `auth` on a 401, and checked before any token lookup.
  - Set `newTestServer` to `Limits{PerSec: -1}`. Add a `newTestServerWith(t, func(*Config))` helper.
  - Add the `jsd serve` flags `--trust-cf` (default false) and `--rate` (default 20 per second).
- [ ] **Step 4:** `go test ./...` → PASS.
- [ ] **Step 5:** Commit `feat: per-IP rate limits behind Cloudflare`.

### Task 2: GPS stripping in `js`

**Files:**
- Create: `internal/exifgps/strip.go`, `internal/exifgps/strip_test.go`, `internal/exifgps/testdata/` (generated fixtures; see Step 1)
- Modify: `internal/cli/put.go` (apply to image files and clipboard images; `--keep-gps` flag)

**Interfaces:**
- Produces: `func Strip(b []byte) (out []byte, changed bool)`, with `len(out) == len(b)` always. On anything it can't parse, it returns `(b, false)`.
- Handles:
  - TIFF-structured EXIF found after an `Exif\0\0` marker. That covers JPEG APP1 and the HEIC/HEIF Exif item. Little- and big-endian are both supported.
  - PNG `eXIf` chunks (raw TIFF), with the chunk CRC recomputed.
  - XMP text: the value of any `exif:GPS\w+` attribute, or the text of any such element, is overwritten with spaces.
- Algorithm (in place, length-preserving):
  1. Find the GPS IFD via tag `0x8825` in IFD0.
  2. For each GPS entry whose value is longer than 4 bytes, zero the out-of-line value bytes.
  3. Zero the entry block and set the GPS IFD entry count to 0.
  4. Set the 0x8825 entry's value to 0.

- [ ] **Step 1: Write the failing tests.** Fixtures are built in the test with a small TIFF builder helper (`buildExif(order binary.ByteOrder, gps bool) []byte`), not checked-in photos.
  - `TestStripGPSJPEGLittleEndian` / `TestStripGPSJPEGBigEndian`:
    - the output has the same length;
    - IFD0 tag 0x8825 now has value 0;
    - the latitude rational bytes are gone (`bytes.Contains(out, latBytes) == false`);
    - the Make tag `"Apple"` is still present;
    - the JPEG still decodes with `image/jpeg`, using a real 8×8 JPEG with the EXIF APP1 spliced in.
  - `TestStripGPSHEICExifItem`: arbitrary box bytes + `Exif\0\0` + TIFF → GPS removed and the rest unchanged.
  - `TestStripGPSPNGeXIf`: a PNG with an eXIf chunk → GPS removed, the CRC is valid, and it decodes with `image/png`.
  - `TestStripGPSXMP`: `exif:GPSLatitude="33,26.5N"` → the value is all spaces and the length is unchanged.
  - `TestStripGPSNoGPSUnchanged`: `changed == false` and the bytes are identical.
  - `TestStripGPSTruncatedExifUnchanged`: the EXIF cut mid-IFD, plus offsets pointing past the end → `(b, false)` and no panic. Also run a fuzz target `FuzzStrip` that asserts no panic and the same length.
  - `TestPutStripsGPS` (cli_test): `js put photo.jpg` against a test server → the uploaded blob has no GPS and its sha256 matches the stripped bytes. `--keep-gps` → the original bytes.
- [ ] **Step 2:** `go test ./internal/exifgps ./internal/cli` → FAIL.
- [ ] **Step 3: Implement.**
  - In `put`, after `OpenLocal`: if the MIME is `image/jpeg`, `image/heic`, `image/heif`, `image/png`, `image/tiff` or `image/webp` and the size is at most 512 MB, read it into memory and call `Strip`.
  - If it changed, replace `LocalFile.Open` with an in-memory reader over the stripped bytes.
  - With `--progress ndjson`, emit `{"phase":"hash"}` as before. No new event types.
- [ ] **Step 4:** `go test ./... && go test ./internal/exifgps -fuzz=FuzzStrip -fuzztime=30s` → PASS.
- [ ] **Step 5:** Commit `feat: strip GPS from photos before hashing`.

### Task 3: Thumbnails and OG tags

**Files:**
- Create: `internal/render/thumb.go`, `internal/render/thumb_test.go`, `internal/server/thumb.go`, `internal/server/og_test.go`
- Modify: `internal/server/public.go` (page fields and route), `web/templates/layout.tmpl` (OG/Twitter tags), `internal/api/manifest.go` (`media.thumbnail_url`, width, height), `internal/server/purge.go` (delete thumb files with their blob)

**Interfaces:**
- Produces: `func render.Thumbnail(r io.Reader, maxW int) (jpeg []byte, w, h int, err error)`. It uses `image.DecodeConfig` first and returns `render.ErrTooLarge` when `w*h > 50_000_000`. It decodes jpeg, png, gif and webp (`golang.org/x/image/webp`), scales with `draw.CatmullRom` to fit width 1200 (never upscales), and encodes JPEG at quality 82.
- The route `GET /{slug}/thumb.jpg` serves `<data>/thumbs/<sha>-1200.jpg`, generated on first request.
  - It is served only when the share is Active, finalized, `KindImage`, and has `MaxViews == nil`. Otherwise it returns 404.
  - It never consumes a view.
  - Headers: `Cache-Control: public, max-age=300`, `X-Robots-Tag: noindex`.
- New `page` fields: `OGImage, OGDescription, CanonicalURL string`.

- [ ] **Step 1: Write the failing tests.**
  - `TestThumbnailScalesDown`: a 3000×2000 PNG → `w == 1200, h == 800`, and the output decodes as JPEG.
  - `TestThumbnailNoUpscale`: 400×300 → 400×300.
  - `TestThumbnailRefusesHugeImage`: a PNG header claiming 20000×20000 → `ErrTooLarge`, returned quickly. Build it with a hand-made IHDR and no full pixel data.
  - `TestViewerHasOGTags` (image share): the HTML contains `og:image" content="<base>/<slug>/thumb.jpg"`, `twitter:card" content="summary_large_image"`, `og:url`, and `og:description` with the kind and size (e.g. `Image · 2.1 KB`).
  - `TestThumbServedWithoutConsumingView`: fetching `/thumb.jpg` twice, then `ConsumeView` count unchanged → 200 `image/jpeg`.
  - `TestThumbNotServedForLimitedShare`: a `--views 3` image share → the viewer has no `og:image` and `/thumb.jpg` is 404. The bot preview card for limited shares also has no `og:image`.
  - `TestThumbGoneAfterExpire`: expire the share → `/thumb.jpg` 404.
  - `TestManifestThumbnailURL`: an image share's manifest has `media.thumbnail_url` set; a non-image's is null.
  - `TestNonImageOGHasNoImage`: a PDF share → `og:description` contains `PDF`, and there is no `og:image`.
- [ ] **Step 2:** `go test ./internal/render ./internal/server -run 'Thumb|OG|Manifest'` → FAIL.
- [ ] **Step 3: Implement.**
  - Generation runs at most once per sha at a time, using a `sync.Map` of mutexes and an atomic write via temp file plus rename.
  - Purge removes `<data>/thumbs/<sha>-*` when it deletes a blob.
  - The layout adds `og:type` (`website`), `og:url`, `og:description`, `og:image` with width and height when set, and `twitter:card`. The card is `summary_large_image` when there is an image, otherwise `summary`.
- [ ] **Step 4:** `go test ./...` → PASS.
- [ ] **Step 5:** Commit `feat: OG tags and image thumbnails for link previews`.

### Task 4: `jsd backup`

**Files:**
- Create: `internal/backup/backup.go`, `internal/backup/backup_test.go`
- Modify: `cmd/jsd/main.go` (the `backup --to DIR [--keep 7]` subcommand), `internal/store/store.go` (`func (s *Store) SnapshotTo(ctx, path string) error` using `VACUUM INTO`)

**Interfaces:**
- Produces: `func backup.Run(ctx context.Context, st *store.Store, blobRoot, dest string, keep int, now time.Time) (Report, error)`, with `type Report struct{ DB string; Copied, Removed int }`.
- Layout: `dest/db/js-YYYYMMDD-HHMMSS.db` (the newest `keep` are kept) and `dest/blobs/<aa>/<sha>`, mirrored.
  - Missing blobs are copied: written to a temp file, sha-verified, then renamed.
  - Blobs absent from the source are removed, so purged content doesn't live on in backups.

- [ ] **Step 1: Write the failing tests.**
  - `TestBackupSnapshotsDBAndCopiesBlobs`: the snapshot opens with `store.Open` and contains the share. The blob files are byte-identical.
  - `TestBackupIsIncremental`: a second run → `Copied == 0`.
  - `TestBackupMirrorsPurge`: delete a blob from the source → the next run has `Removed == 1`.
  - `TestBackupKeepsNewestN`: 9 runs with advancing `now` and `keep=7` → 7 db files, the newest ones.
  - `TestBackupRecopiesWrongSize`: a dest blob truncated to half its size is re-copied on the next run. Dest blobs are checked by size, not re-hashed each night; a same-size corruption goes undetected, and that's accepted.
- [ ] **Step 2:** `go test ./internal/backup` → FAIL.
- [ ] **Step 3:** Implement. `jsd backup` prints the Report as one line.
- [ ] **Step 4:** `go test ./...` → PASS.
- [ ] **Step 5:** Commit `feat: jsd backup (db snapshot + blob mirror)`.

### Task 5: Deploy kit (systemd, tunnel, Makefile, runbook)

**Files:**
- Create:
  - `deploy/jsd.service`
  - `deploy/justshare-backup.service`
  - `deploy/justshare-backup.timer`
  - `deploy/cloudflared-justshare.yml`
  - `deploy/install.sh` (runs on the box)
  - `deploy/README.md` (runbook)
  - `deploy/deploy_test.go` (static checks)
- Modify: `Makefile` (`build-linux` honours `GOARCH`, plus `deploy` and `install` targets), `README.md` (a link to the runbook)

**Fixed values:**
- User/group `justshare`; data in `/var/lib/justshare` (`StateDirectory=justshare`); binary at `/usr/local/bin/jsd`; backups in `/var/backups/justshare` (override with `JS_BACKUP_DIR` in `/etc/default/justshare`).
- `jsd.service` ExecStart: `/usr/local/bin/jsd --data /var/lib/justshare serve --addr 127.0.0.1:8790 --base https://js.btv.pw --content-base https://jsu.btv.pw --trust-cf`.
  - `Restart=on-failure`, `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`, `ReadWritePaths=/var/lib/justshare`.
- The timer runs `OnCalendar=*-*-* 03:30`, `Persistent=true`.
- The cloudflared ingress routes `js.btv.pw` and `jsu.btv.pw` to `http://127.0.0.1:8790`, then `http_status:404`.
  - The tunnel is named `justshare`.
  - Credentials live at `/etc/cloudflared/justshare.json`.
  - It runs as `cloudflared --config /etc/cloudflared/justshare.yml tunnel run` in a `cloudflared-justshare.service` unit we ship, so it never touches another tunnel's config.
- `make deploy HOST=user@box [GOARCH=arm64]`: `build-linux`, scp the binary to `/tmp/jsd`, then over ssh `sudo install -m755 /tmp/jsd /usr/local/bin/jsd && sudo systemctl restart jsd && curl -fsS 127.0.0.1:8790/healthz`.
- `make install HOST=…`: copy `deploy/` over, then run `sudo deploy/install.sh`. It is idempotent: it creates the user and directories, installs the units, runs `daemon-reload`, and runs `enable --now jsd justshare-backup.timer`. It does not start the tunnel unit until the credentials file exists, and prints the next step instead.

- [ ] **Step 1: Write the failing test** `TestDeployFiles`:
  - the unit files parse as INI-ish key=value under sections;
  - jsd.service's ExecStart contains `--trust-cf` and `127.0.0.1:8790`;
  - the cloudflared yml lists both hostnames and ends with `http_status:404`;
  - `bash -n deploy/install.sh` passes.
- [ ] **Step 2:** `go test ./deploy` → FAIL (files missing).
- [ ] **Step 3:** Write the files and the runbook. The runbook covers:
  - one-time tunnel creation, from the Mac (which already holds `cert.pem` for btv.pw) or the box: `cloudflared tunnel create justshare`, `cloudflared tunnel route dns justshare js.btv.pw`, the same for `jsu.btv.pw`, and copying the credentials JSON to the box;
  - `make install`, `jsd token create`, then `js token set`;
  - checking `curl https://js.btv.pw/healthz`.
- [ ] **Step 4:** `go test ./... && make build-linux GOARCH=arm64 && make build-linux` → PASS; `file dist/jsd-linux` shows a static ELF.
- [ ] **Step 5:** Commit `feat: systemd + cloudflared deploy kit and runbook`.

### Task 6: Default server in the CLI and an end-to-end local check

**Files:** Modify `internal/cli/config.go` (no code default change; document `js token set --server https://js.btv.pw`) and `README.md`. This task also runs the verification.

- [ ] **Step 1:** Run an end-to-end check locally with `--trust-cf`, sending requests with `CF-Connecting-IP` via curl:
  - a burst produces 429s for one IP but not for another;
  - an iPhone JPEG with GPS (built by the test helper and written out) shared via `js` → the downloaded raw file has no GPS, checked with `exiftool` if present, or else with `exifgps` test logic via `go run`;
  - the viewer HTML has OG tags, `/thumb.jpg` renders, and `jsd backup` runs twice.
- [ ] **Step 2:** Update `docs/PLAN.md`: mark M2's code as done, and note that "go live" waits on the box details.
- [ ] **Step 3:** Commit `docs: M2 runbook and verification`.

Going live (running `make install` / `make deploy` against the real box) is **not** part of this plan's execution. It needs the box's hostname and architecture and an approval from Felipe, since it is an outward-facing action.
