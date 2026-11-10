#!/usr/bin/env bash
# One-time, idempotent setup on the Linux box. Run with sudo from the copied deploy/ dir
# (make install does this). Safe to re-run: it never touches other services or tunnels.
set -euo pipefail
cd "$(dirname "$0")"
[[ $EUID -eq 0 ]] || { echo "run with sudo" >&2; exit 1; }

id justshare &>/dev/null || useradd --system --home-dir /var/lib/justshare --shell /usr/sbin/nologin justshare
install -d -o justshare -g justshare -m 750 /var/lib/justshare

if [[ ! -f /etc/default/justshare ]]; then
  echo "JS_BACKUP_DIR=/var/backups/justshare" > /etc/default/justshare
fi
# shellcheck disable=SC1091
source /etc/default/justshare
install -d -o justshare -g justshare -m 750 "${JS_BACKUP_DIR:-/var/backups/justshare}"

[[ -f jsd ]] && install -m 755 jsd /usr/local/bin/jsd
[[ -x /usr/local/bin/jsd ]] || { echo "no /usr/local/bin/jsd (copy the linux build next to this script)" >&2; exit 1; }

install -m 644 jsd.service justshare-backup.service justshare-backup.timer cloudflared-justshare.service /etc/systemd/system/
install -d -m 755 /etc/cloudflared
install -m 644 cloudflared-justshare.yml /etc/cloudflared/justshare.yml
systemctl daemon-reload
systemctl enable --now jsd.service justshare-backup.timer
systemctl restart jsd.service

for i in 1 2 3 4 5; do curl -fsS 127.0.0.1:8790/healthz >/dev/null && break; sleep 1; done
curl -fsS 127.0.0.1:8790/healthz >/dev/null && echo "jsd: healthy on 127.0.0.1:8790"

if [[ -f /etc/cloudflared/justshare.json ]]; then
  [[ -x /usr/bin/cloudflared ]] || { echo "install cloudflared (/usr/bin/cloudflared) first" >&2; exit 1; }
  chown justshare:justshare /etc/cloudflared/justshare.json
  chmod 600 /etc/cloudflared/justshare.json
  systemctl enable --now cloudflared-justshare.service
  echo "tunnel: cloudflared-justshare running"
else
  echo "next: put the tunnel credentials at /etc/cloudflared/justshare.json and re-run (see deploy/README.md)"
fi
