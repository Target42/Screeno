#!/bin/bash
# Installiert den Screeno-Server auf Debian oder Ubuntu.
#
# Aufruf als Root:
#   install.sh /pfad/zu/screeno
#
# Ohne Pfad nimmt das Skript ./screeno neben sich oder screeno im
# aktuellen Verzeichnis. ffmpeg muss danach für Videos da sein.

set -euo pipefail

if [ "$(id -u)" -ne 0 ]; then
  echo "Die Installation braucht Root." >&2
  exit 1
fi

ROOT=$(cd "$(dirname "$0")" && pwd)
BIN=${1:-}
if [ -z "$BIN" ]; then
  if [ -x "$ROOT/screeno" ]; then
    BIN=$ROOT/screeno
  elif [ -x ./screeno ]; then
    BIN=./screeno
  else
    echo "Die Programmdatei screeno fehlt." >&2
    exit 1
  fi
fi
if [ ! -f "$BIN" ]; then
  echo "Die Programmdatei fehlt: $BIN" >&2
  exit 1
fi

install -d -m 0750 /var/lib/screeno
if ! getent group screeno >/dev/null; then
  addgroup --system screeno
fi
if ! getent passwd screeno >/dev/null; then
  adduser --system --ingroup screeno --home /var/lib/screeno --no-create-home \
    --shell /usr/sbin/nologin --gecos "Screeno Server" screeno
fi

install -d -m 0755 /etc/screeno
install -d -o screeno -g screeno -m 0750 /var/lib/screeno
install -m 0755 "$BIN" /usr/bin/screeno
install -m 0644 "$ROOT/screeno.service" /usr/lib/systemd/system/screeno.service
if [ ! -f /etc/screeno/server.env ]; then
  install -m 0640 -o root -g screeno "$ROOT/server.env" /etc/screeno/server.env
fi

if ! command -v ffmpeg >/dev/null || ! command -v ffprobe >/dev/null; then
  echo "ffmpeg fehlt. Ohne ffmpeg lehnt der Server Videos ab." >&2
fi

systemctl daemon-reload
systemctl enable screeno.service
systemctl restart screeno.service
echo "Screeno-Server läuft. Oberfläche: http://$(hostname -I 2>/dev/null | awk '{print $1}'):8090/"
