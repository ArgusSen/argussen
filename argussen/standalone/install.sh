#!/bin/bash
# Installs or updates ArgusSen as an ordinary service on Debian 13 (or newer) and Ubuntu 24.04 (or newer) – in a virtual machine, an
# LXC container or on a PC, without Docker.
#
#   wget -O install.sh https://github.com/ArgusSen/argussen/releases/latest/download/install.sh
#   sudo bash install.sh                     (as root: without sudo) install, or update to the newest version
#   sudo bash install.sh <package.tar.gz>    the same from a downloaded package
#   sudo bash install.sh --remove            remove the program; settings and recordings are left
#
# The first time, these can be given in front (e.g. sudo ARGUSSEN_PORT=80 bash install.sh); later they are changed in
# /etc/argussen.env, and this script is run again:
#   ARGUSSEN_PORT (8080)   ARGUSSEN_DATA (/var/lib/argussen)   ARGUSSEN_RECORDINGS (/var/lib/argussen/recordings)
#   ARGUSSEN_LANGUAGE (en) ARGUSSEN_AI (builtin)
set -euo pipefail
export LC_ALL=C # what apt prints is read below, and it is translated on a machine in another language

URL=${ARGUSSEN_URL:-https://github.com/ArgusSen/argussen/releases/latest/download}
APP=/opt/argus
ENVFILE=/etc/argussen.env
UNIT=/etc/systemd/system/argussen.service
stop() { echo "ERROR: $*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || stop "run it as root (sudo bash install.sh)"
[ -d /run/systemd/system ] || stop "this needs a machine with systemd"

if [ "${1:-}" = --remove ]; then
  systemctl disable --now argussen 2>/dev/null || true
  rm -rf "$UNIT" "$APP" "$APP.old" "$APP.new"
  systemctl daemon-reload
  echo "ArgusSen is removed. Its settings ($ENVFILE), database and recordings are left – delete them yourself if you do not need them."
  exit 0
fi

case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64) ARCH=arm64 ;;
  *) stop "only for 64-bit PCs (x86_64) and 64-bit ARM" ;;
esac

echo "Installing what ArgusSen needs (ffmpeg, jq, curl) …"
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1
command -v apt-get >/dev/null || stop "only for Debian and Ubuntu – use the Docker version on other systems"
apt-get update -qq
MAJOR=$(apt-cache policy ffmpeg | sed -n 's/^ *Candidate: \([0-9]*:\)\?\([0-9]*\)\..*/\2/p')
[ "${MAJOR:-0}" -ge 6 ] || stop "ffmpeg here is version ${MAJOR:-unknown}; ArgusSen needs 6 or newer (Debian 13, Ubuntu 24.04) – or use the Docker version"
apt-get install -y -qq --no-install-recommends ffmpeg jq curl ca-certificates tzdata >/dev/null

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
NAME=argussen-server-linux-$ARCH.tar.gz
if [ -n "${1:-}" ]; then
  cp "$1" "$TMP/$NAME"
else
  echo "Downloading ArgusSen …"
  curl -fsSL -o "$TMP/$NAME" "$URL/$NAME"
  curl -fsSL -o "$TMP/$NAME.sha256" "$URL/$NAME.sha256"
  (cd "$TMP" && sha256sum -c --status "$NAME.sha256") || stop "the download is damaged (wrong checksum) – try again"
fi
rm -rf "$APP.new"
mkdir "$APP.new"
tar -xzf "$TMP/$NAME" -C "$APP.new" --no-same-owner
chmod -R u=rwX,go=rX "$APP.new" # "nobody" must be able to run the decoder, whatever this machine's umask is
[ -x "$APP.new/argus" ] && [ -x "$APP.new/start.sh" ] || stop "that is not an ArgusSen package"
"$APP.new/argus" -h >/dev/null 2>&1 || stop "the package does not run on this machine ($ARCH)"

if [ ! -e "$ENVFILE" ]; then
  P=${ARGUSSEN_PORT:-8080}
  ! ss -Hltn "sport = :$P" 2>/dev/null | grep -q . || stop "port $P is in use – choose another: sudo ARGUSSEN_PORT=8090 bash install.sh"
  D=${ARGUSSEN_DATA:-/var/lib/argussen}
  cat > "$ENVFILE" <<E
# ArgusSen's settings. After a change: systemctl restart argussen (after changing a folder: run install.sh again).
ARGUSSEN_PORT=$P
ARGUSSEN_LANGUAGE=${ARGUSSEN_LANGUAGE:-en}
# the AI until another is chosen in ArgusSen (Settings → General): builtin | external (then also ARGUSSEN_AI_URL=http://…) | none
ARGUSSEN_AI=${ARGUSSEN_AI:-builtin}
# the database, the settings and the AI model – on the machine's own disk
ARGUSSEN_DATA=$D
# the recordings – e.g. a NAS mounted in /etc/fstab
ARGUSSEN_RECORDINGS=${ARGUSSEN_RECORDINGS:-$D/recordings}
# behind a reverse proxy (see the guide)
#ARGUSSEN_WEB_EVERYWHERE=true
#ARGUSSEN_TRUSTED_PROXIES=192.168.1.5
TZ=$(cat /etc/timezone 2>/dev/null || timedatectl show -p Timezone --value)
E
fi
value() { sed -n "s/^$1=//p" "$ENVFILE" | tail -1; }
DATA=$(value ARGUSSEN_DATA) REC=$(value ARGUSSEN_RECORDINGS) PORT=$(value ARGUSSEN_PORT)
for d in "$DATA" "$REC"; do case "$d" in /*[!A-Za-z0-9/._-]* | / | "" | [!/]*) stop "\"$d\" in $ENVFILE is not a usable folder" ;; esac; done
install -d -m 700 "$DATA"
[ -d "$REC" ] || install -d -m 755 "$REC"
# the recordings are on a drive of their own (a NAS, a second disk): without it, ArgusSen waits instead of filling this machine's disk
MOUNT=$(value ARGUSSEN_STORAGE_MOUNT)
[ -z "$MOUNT" ] || case "$REC/" in "$MOUNT"/*) mountpoint -q "$MOUNT" || stop "the drive $MOUNT is not mounted – mount it first" ;; esac
MOUNT=$(findmnt -n -o TARGET -T "$REC")
sed -i '/^ARGUSSEN_STORAGE_MOUNT=/d' "$ENVFILE"
[ "$MOUNT" = / ] || [ "$MOUNT" = "$(findmnt -n -o TARGET -T "$DATA")" ] || echo "ARGUSSEN_STORAGE_MOUNT=$MOUNT" >> "$ENVFILE"
grep -q 'STORAGE_MOUNT' "$ENVFILE" && echo "The recordings are on the drive $MOUNT"

# Like in Docker it runs as root with few rights; what reads the cameras' video (ffmpeg, the decoder, the AI) runs as "nobody".
cat > "$UNIT" <<E
[Unit]
Description=ArgusSen (NVR)
Documentation=https://github.com/ArgusSen/argussen
Wants=network-online.target
After=network-online.target remote-fs.target time-sync.target

[Service]
EnvironmentFile=$ENVFILE
ExecStart=$APP/start.sh
Restart=always
RestartSec=5
TimeoutStopSec=30
CapabilityBoundingSet=CAP_CHOWN CAP_DAC_OVERRIDE CAP_FOWNER CAP_KILL CAP_SETUID CAP_SETGID CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
E
# folders of its own need nested containers in LXC (Proxmox: Options → Features → nesting)
if systemd-run -q --wait -p ProtectSystem=full -p PrivateTmp=yes true 2>/dev/null; then
  printf 'ProtectSystem=full\nPrivateTmp=yes\n' >> "$UNIT"
fi
printf '\n[Install]\nWantedBy=multi-user.target\n' >> "$UNIT"

systemctl stop argussen 2>/dev/null || true
rm -rf "$APP.old"
[ ! -e "$APP" ] || mv "$APP" "$APP.old"
mv "$APP.new" "$APP"
systemctl daemon-reload
systemctl enable -q argussen
systemctl start argussen
echo "Starting (the first time, the AI model is downloaded: 27 MB) …"
for i in $(seq 90); do
  if curl -fs -m 2 "http://127.0.0.1:$PORT/api/setup" >/dev/null; then
    rm -rf "$APP.old"
    IP=$(hostname -I | cut -d' ' -f1)
    echo
    echo "ArgusSen is running. Open this address on a computer in the same network:  http://$IP:$PORT"
    echo "Settings: $ENVFILE   Log: journalctl -u argussen   Update: run this script again"
    exit 0
  fi
  sleep 1
done
journalctl -u argussen -n 15 --no-pager >&2 || true
if [ -e "$APP.old" ]; then
  systemctl stop argussen || true
  rm -rf "$APP" && mv "$APP.old" "$APP"
  systemctl start argussen
  stop "the new version did not start – the previous one runs again"
fi
stop "ArgusSen did not start – see the lines above"
