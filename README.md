# Just Share

Get a link for a file, an image, a video, a Markdown note or an HTML report, straight from the
command line, and soon from a macOS menu bar app that works like a second clipboard.
Self-hosted at home and free to run. See [`docs/SPEC.md`](docs/SPEC.md) and [`docs/PLAN.md`](docs/PLAN.md).

## Pieces
- `jsd`: the server (Go, SQLite, files on disk, resumable tus uploads).
- `js`: the CLI. It is also the upload engine for the Mac app (`--progress=ndjson`).

## Dev quickstart
```sh
make test                 # vet + race tests
make token-dev            # prints a js_… token (shown once)
make run-dev              # jsd on http://localhost:8790 (content host http://127.0.0.1:8790)

export JS_TOKEN=js_…      # or: ./dist/js token set
./dist/js report.html     # ✓ http://localhost:8790/k7Qz2mPa  (copied)
./dist/js notes.md --once
pbpaste | ./dist/js - --md --title "Meeting notes"
./dist/js --clip          # image or text on the clipboard
./dist/js ls
./dist/js read http://localhost:8790/k7Qz2mPa --text   # works without a token
./dist/js expire k7Qz2mPa && ./dist/js revive k7Qz2mPa
```

Shares never expire unless you ask (`--ttl 24h`, `--views 5`, `--once`, `js expire`).
Expired content can be revived for 7 days, then it's purged.

## Agents
Every share URL also resolves to JSON: `curl -H 'Accept: application/json' <url>` or `<url>.json`.
The manifest lists each file's `raw_url`.

## Privacy
Photos (JPEG, HEIC, PNG, TIFF, WebP) have their GPS location removed by `js` before upload; camera, date and orientation stay. The file on your disk is not changed. `--keep-gps` opts out. Video location metadata is not stripped yet.

## Hosting at home
See [`deploy/README.md`](deploy/README.md): systemd units, a dedicated cloudflared tunnel for `js.btv.pw` / `jsu.btv.pw`, nightly `jsd backup`, and `make install` / `make deploy HOST=user@box`.
