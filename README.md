# Just Share

Get a link for a file, an image, a video, a Markdown note or an HTML report, straight from the
command line, or from a macOS menu bar app that works like a second clipboard.
Self-hosted at home and free to run. See [`docs/SPEC.md`](docs/SPEC.md) and [`docs/PLAN.md`](docs/PLAN.md).

## Pieces
- `jsd`: the server (Go, SQLite, files on disk, resumable tus uploads).
- `js`: the CLI. It is also the upload engine for the Mac app (`--progress=ndjson`).

## Dev quickstart
```sh
make test                 # vet + race tests
make token-dev            # prints a js_… token (shown once)
make run-dev              # jsd on http://localhost:8790 (content host http://127.0.0.1:8790)

export JS_SERVER=http://localhost:8790   # js defaults to https://js.btv.pw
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

## Editing together
A Markdown share can be opened up so that whoever has the link can change the text and comment
on it. There is no login: people type a name.

```sh
./dist/js notes.md --collab      # anyone with the link can edit and comment
./dist/js collab k7Qz2mPa off    # stop it (history and comments stay, read-only); `on` to resume
```

The page has two views. **Final** is the document as it now reads. **Changes** shows what
differs from the text you last published: removed text in red, added text in green. Every save
is kept as a version with the name of who saved it, and any version can be downloaded as `.md`
or restored. Comments attach to a paragraph, take replies and can be resolved or reopened.

```sh
./dist/js pull k7Qz2mPa notes.md            # bring the edited Markdown back into your file
./dist/js notes.md --update k7Qz2mPa        # after your own changes, publish it as the next version
./dist/js accept k7Qz2mPa                   # or take their text as it is; Changes compares from here
./dist/js comment ls k7Qz2mPa               # list comments
./dist/js comment rm k7Qz2mPa 12            # remove comment 12 and its replies
```

`--update` is refused while the share holds edits made from the link that you have not pulled,
because your file does not contain them: `js pull` first, or pass `--force` to discard them. Collab works for single Markdown
files only and cannot be combined with `--views` or `--once`. A share holds at most 1,000
versions and 2,000 comments, and a document at most 1 MB.

## Mac app (parallel clipboard)
A menu bar app with its own copy and paste. The system ⌘C/⌘V and clipboard are left alone.

```sh
make run-dev      # terminal 1: the server
make token-dev    # prints a js_… token
make app-run      # builds and opens "Just Share" (a link icon in the menu bar)
make app-install  # copies it to /Applications and links ~/.local/bin/js to its bundled js
```
Click the icon, open the gear menu → Settings…, paste the token and press "Save and test".

| Shortcut | What it does |
|---|---|
| ⌃⌘C | Shares the selection: files in Finder, an image, a web selection, or text. |
| ⌃⌘V | Types the current item's link at the cursor. It works before the upload finishes. |
| ⌃⌘S | Drag a region of the screen to share it as a PNG. Esc cancels. |

You can also drop files onto the icon. Click an item in the list to make it the one ⌃⌘V pastes.
macOS asks for Accessibility the first time you use ⌃⌘C or ⌃⌘V, and for Screen Recording the first
time you use ⌃⌘S (relaunch the app after allowing that one). Shortcuts can be changed in Settings.

The logic lives in `macos/JustShareCore` (`make app-test`); the app in `macos/JustShare` (xcodegen).
Region recording (⌃⌘R), launch at login and a notarized download are not built yet.

## Agents
`skills/just-share/SKILL.md` teaches Claude Code to share, read and review with `js`; `make skill-install` copies it to `~/.claude/skills`.

Every share URL also resolves to JSON: `curl -H 'Accept: application/json' <url>` or `<url>.json`.
The manifest lists each file's `raw_url`.

## Privacy
Photos (JPEG, HEIC, PNG, TIFF, WebP) have their GPS location removed by `js` before upload; camera, date and orientation stay. The file on your disk is not changed. `--keep-gps` opts out. Video location metadata is not stripped yet.

## Hosting at home
See [`deploy/README.md`](deploy/README.md): systemd units, a dedicated cloudflared tunnel for `js.btv.pw` / `jsu.btv.pw`, nightly `jsd backup`, and `make install` / `make deploy HOST=user@box`.
