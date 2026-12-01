---
name: just-share
description: Use when the user asks to share, send, publish or get a link for a file, image, screenshot, video, Markdown note or HTML report with Just Share (the `js` command, js.btv.pw links), wants a document others can edit or comment on, or hands over a js.btv.pw link to read, or to collect the edits and comments left on one.
---

# Just Share

`js` turns a file, stdin or the clipboard into a link on the user's own server (default
`https://js.btv.pw`). The link is unlisted but public: anyone who has it can open it. Share what
the user asked to share, nothing more.

`js` prints `✓ <url>  (copied)` and puts the link on the clipboard. Give the user that URL.

## Share something

| The user wants | Command |
|---|---|
| A link for a file | `js report.html` |
| Text you wrote, as a rendered note | `js - --md --title "Meeting notes" < notes.md` (or pipe it in) |
| What is on the clipboard | `js --clip` |
| A link that stops working | `--ttl 24h` (also `90m`, `7d`), `--views 5`, or `--once` (gone after one view) |
| A readable address | `--slug q3-report` (3 to 64 of a-z, 0-9, `-`) |
| The same link, new content | `js report.html --update SLUG` |
| A document others can edit and comment on | `js notes.md --collab` (see below) |

These options combine with any of the commands above. The title defaults to the file name; give
`--title` for text from stdin. `--update` keeps the share's title and settings.
Add `--json` when you need to read the result (slug, URL, version) instead of showing it.
Add `--no-copy` when sharing several things in a row, so the clipboard keeps the one the user wants.
The kind (html, markdown, image, video, document, text, file) is detected; `--kind` or `--md` overrides it.
Photos have their GPS location removed before upload. Pass `--keep-gps` only if the user asks for it.

## Manage shares

```sh
js ls                 # the user's shares; -q TEXT searches, --status active|expired
js info SLUG          # one share: version, views, expiry, collab
js expire SLUG        # stop it now (js revive SLUG undoes that for 7 days)
js rm SLUG            # delete; content is purged after 7 days
```

Everywhere in this skill, `SLUG` can be the slug or the whole URL. Deleting or expiring a share breaks a link someone may
be using: do it only when asked.

## Read a share

Works on any Just Share link and needs no token.

```sh
js read URL --text    # the Markdown, text or HTML source on stdout (a title line goes to stderr)
js read URL --json    # the manifest: kind, title, version, files with a raw_url each
js read URL --raw > picture.png   # the bytes of a non-text file
```

Without `js`: `curl -H 'Accept: application/json' URL` returns the same manifest.
A share with a view limit loses a view each time it is read: do not read back a `--once` link to
check it. `js info SLUG` is safe.

## Documents people edit together

Only single Markdown files, and not with `--views` or `--once`.

```sh
js notes.md --collab        # anyone with the link can edit the Markdown and comment; no login
js collab SLUG off          # stop editing (history and comments stay, read-only); on resumes
```

The page shows the document as it now reads (Final) and what changed since the owner's last
published text (Changes, at `URL?view=changes`). Every save is a version with the saver's name.

**Bringing a review back.** When the user says the reviewers are done:

```sh
js pull SLUG notes.md              # 1. the reviewers' Markdown overwrites the local file
js comment ls SLUG --json          # 2. the comments (fields below)
# 3. edit notes.md as the comments ask
js notes.md --update SLUG --json   # 4. publish the result; the output has the new version number
```

Pull first, then edit: step 4 only works on a file that started from the current text. If the
local file has changes that were never published, copy it aside before pulling and carry them over. If it is
refused with "this share has edits made from its link that your file does not include", someone
saved after your pull (or you never pulled). Keep your work aside, `js pull` again, redo your
changes on the new text, and update. `--force` skips the check and replaces the current text
with your file; use it only when the user says to discard the reviewers' edits.

If the user takes the reviewers' text as it is and you have nothing to publish, run
`js accept SLUG` instead of steps 3 and 4: the Changes view then starts from that text. It is
not needed before or after `--update`.

**Comments.** `js comment ls SLUG --json` returns a list of:

| Field | Meaning |
|---|---|
| `id`, `author`, `body`, `created_at`, `version` | the comment, and the version it was written on |
| `parent_id` | present on replies: the `id` of the thread they answer |
| `quote`, `anchor` | the start of the paragraph the thread is about and an id for it; `quote` is `""` for the whole document |
| `resolved_at`, `resolved_by` | present once the thread is resolved |

Do what a comment plainly asks. A comment that asks a question or needs a choice is the user's
to answer: leave it open, do not reply, and tell the user about it.

There is no `js` command for replying; the routes are public and take JSON. `URL` is the share's
link. Sign with the name the user gives you, or "Claude" (the name "owner" is refused).

```sh
URL=https://js.btv.pw/SLUG
curl -sS -X POST "$URL/comments" -H 'Content-Type: application/json' \
  -d '{"author":"Claude","body":"Done in v4.","parent_id":12}'          # reply to thread 12
curl -sS -X POST "$URL/comments/12/resolve" -H 'Content-Type: application/json' \
  -d '{"author":"Claude"}'                                              # or .../reopen
js comment rm SLUG 12       # owner only: delete a comment and its replies
```

Reply to and resolve only threads (comments without `parent_id`), and only after what they asked
for is in the published text.

## When it does not work

| What you see | What to do |
|---|---|
| `no token` / `missing bearer token` | Ask the user to run `js token set` in their own terminal. Do not ask them to paste the token to you, and never print one. |
| `unknown flag: --collab` or `unknown command "pull"` | The installed `js` predates collaborative shares. Say so; the user updates it with `make app-install` in the Just Share repo. |
| `only single-file Markdown shares can be collaborative` | The file is not Markdown. Offer a normal share, or `--md` if it really is Markdown text. |
| `share has expired` | `js revive SLUG` if the user owns it and it expired under 7 days ago. |
| `slug already taken` | Pick another `--slug`, or `--update` that slug if the user meant to replace it. |
| A local or test server | `--server http://localhost:8790`, or `JS_SERVER` in the environment. |
