# Going live at home (M2 runbook)

`jsd` runs on the home Linux box under systemd, behind its **own** cloudflared tunnel `justshare`. The MacBook's dev tunnel (`cce61bff…`, `~/.cloudflared/config.yml`) is never touched.

```
Internet → Cloudflare (TLS, WAF) → tunnel "justshare" → cloudflared on the box → 127.0.0.1:8790 jsd
            js.btv.pw  (viewer, API)   jsu.btv.pw (sandboxed user content)
```

## What's in this folder

| File | Installed to | Purpose |
|---|---|---|
| `jsd.service` | `/etc/systemd/system/` | The server, as user `justshare`, data in `/var/lib/justshare`, `--trust-cf` |
| `cloudflared-justshare.service` | `/etc/systemd/system/` | Runs only the `justshare` tunnel with its own config |
| `cloudflared-justshare.yml` | `/etc/cloudflared/justshare.yml` | Ingress: `js.btv.pw` and `jsu.btv.pw` → `127.0.0.1:8790` |
| `justshare-backup.service` + `.timer` | `/etc/systemd/system/` | `jsd backup` nightly at 03:30 into `$JS_BACKUP_DIR` |
| `install.sh` | run once with sudo | Creates the user and directories, installs and enables the units. Idempotent |

## One-time setup

You need the box's SSH address (`HOST=user@box`) and its architecture: `uname -m` prints `x86_64` (use `GOARCH=amd64`) or `aarch64` (use `GOARCH=arm64`).

1. **Install cloudflared on the box.** Debian/Ubuntu: Cloudflare's apt repo, `apt install cloudflared`. It should end up at `/usr/bin/cloudflared`.
2. **Create the tunnel.** Do this on the Mac, which already holds `~/.cloudflared/cert.pem` for btv.pw:
   ```sh
   cloudflared tunnel create justshare          # writes ~/.cloudflared/<UUID>.json
   cloudflared tunnel route dns justshare js.btv.pw
   cloudflared tunnel route dns justshare jsu.btv.pw
   scp ~/.cloudflared/<UUID>.json $HOST:/tmp/justshare.json
   ssh $HOST 'sudo install -d /etc/cloudflared && sudo mv /tmp/justshare.json /etc/cloudflared/justshare.json'
   ```
   `tunnel create` does not modify `config.yml`, so the dev tunnel keeps working.
3. **Install everything:** `make install HOST=user@box GOARCH=amd64`. When it finishes, it prints `jsd: healthy` and `tunnel: … running`.
4. **Create your token and point `js` at it:**
   ```sh
   ssh $HOST 'sudo -u justshare jsd --data /var/lib/justshare token create --name macbook'
   js token set --server https://js.btv.pw <token>
   ```
5. **Check:**
   - `curl https://js.btv.pw/healthz` prints `ok`.
   - `js ~/Desktop/test.png` gives a `https://js.btv.pw/…` link that opens on your phone over LTE.

## Upgrades

`make deploy HOST=user@box GOARCH=amd64` builds, copies, restarts and health-checks the server. A restart drops in-flight uploads for a second; `js` resumes them on retry.

## Backups

- `systemctl list-timers justshare-backup.timer` shows the next run.
- `journalctl -u justshare-backup` shows its report line.
- The backup keeps 7 nightly DB snapshots (`$JS_BACKUP_DIR/db/js-*.db`) and a blob mirror (`blobs/`). Purged blobs are removed from the mirror too.
- To put it on a second disk, set `JS_BACKUP_DIR=/mnt/disk2/justshare` in `/etc/default/justshare` and re-run `install.sh`.

**Restore:** stop `jsd`, copy a snapshot to `/var/lib/justshare/js.db`, `rsync` the `blobs/` folder back, `chown -R justshare:`, then start `jsd`.

## Optional hardening (free, in the Cloudflare dashboard)

- A WAF rate-limiting rule on `js.btv.pw/v1/*`.
- Bot Fight Mode **off** for `jsu.btv.pw`, so embedded media isn't challenged.
