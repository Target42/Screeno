#!/bin/bash
# Stellt die Dateien zusammen, die auf den USB-Stick kopiert werden.
#
# Läuft auf Linux mit Root. Die Kartendatei kommt aus image/build.sh.
# Aufruf: stick.sh [image/out/screeno-<stand>.img.xz]
# Ergebnis: image/out/stick/
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
# shellcheck disable=SC1091
source "$ROOT/image/layout.env"
# shellcheck disable=SC1091
source "$ROOT/image/stick.lock"

if [ "$(id -u)" -ne 0 ]; then
  exec sudo --preserve-env=SCREENO_CACHE bash "$0" "$@"
fi

CALLER_UID=${SUDO_UID:-}
CALLER_GID=${SUDO_GID:-}
OUT=$ROOT/image/out
WORK=$ROOT/image/work/stick
CACHE=${SCREENO_CACHE:-/var/cache/screeno}
TREE=$WORK/tree
OVERLAY=$WORK/overlay
STICK=$OUT/stick

give_back() {
  [ -n "$CALLER_UID" ] || return 0
  local path
  for path in "$OUT" "$WORK"; do
    [ -e "$path" ] || continue
    chown -R "$CALLER_UID:$CALLER_GID" "$path" || true
  done
  return 0
}

cleanup() {
  give_back
}
trap cleanup EXIT

need_space() {
  local avail
  avail=$(df -B1 --output=avail "$1" | awk 'END {print $1}')
  if [ "$avail" -lt "$2" ]; then
    echo "Zu wenig Platz unter $1: frei $avail, gebraucht $2" >&2
    exit 1
  fi
}

fetch() {
  local url=$1
  local name=$2
  local sum=$3
  local dest=$CACHE/$name
  if [ ! -f "$dest" ] || ! printf '%s  %s\n' "$sum" "$dest" | sha256sum -c -; then
    echo "Lade $name"
    curl -fL --retry 5 --retry-delay 2 -o "$dest.partial" "$url"
    mv "$dest.partial" "$dest"
    printf '%s  %s\n' "$sum" "$dest" | sha256sum -c -
  fi
}

xz_uncompressed() {
  xz -l --robot "$1" | awk -F '\t' '$1=="totals" { print $5 }'
}

rewrite_cmdline() {
  local file=$1 line tok
  line=$(tr -d '\n' < "$file")
  line=$(printf '%s' "$line" | sed -E 's/(^| )quiet( |$)/ /g')
  for tok in modules=loop,squashfs,sd-mod,usb-storage console=tty1 \
    vt.global_cursor_default=0 logo.nologo \
    video=HDMI-A-1:1920x1080@60D video=HDMI-A-2:1920x1080@60D; do
    case " $line " in
      *" $tok "*) ;;
      *) line="$line $tok" ;;
    esac
  done
  line=$(printf '%s' "$line" | sed -E 's/ +/ /g; s/^ //; s/ $//')
  printf '%s\n' "$line" > "$file"
}

install_host_tools() {
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  apt-get install -y --no-install-recommends \
    curl ca-certificates xz-utils \
    openssl python3 tar gzip gawk file
}

extract_tools() {
  python3 - "$OVERLAY" "$@" <<'PY'
import gzip, io, os, sys, tarfile
overlay = sys.argv[1]
wanted = {
    "usr/bin/openssl",
    "usr/bin/xz",
    "usr/lib/libssl.so.3",
    "usr/lib/libcrypto.so.3",
    "usr/lib/liblzma.so.5",
}
found = set()

def take(tar, member, name):
    if ".." in name.split("/") or name.startswith("/"):
        sys.exit("unsicherer pfad: " + name)
    dest = os.path.join(overlay, name)
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    if member.issym() or member.islnk():
        if os.path.lexists(dest):
            os.remove(dest)
        os.symlink(member.linkname, dest)
    elif member.isfile():
        src = tar.extractfile(member)
        if src is None:
            sys.exit("leer: " + name)
        with open(dest, "wb") as out:
            out.write(src.read())
        os.chmod(dest, 0o755 if name.startswith("usr/bin/") else 0o644)
    else:
        return
    found.add(name)

for apk in sys.argv[2:]:
    data = open(apk, "rb").read()
    start = data.find(b"\x1f\x8b")
    if start < 0:
        sys.exit("apk ohne gzip: " + apk)
    tar = tarfile.open(fileobj=io.BytesIO(gzip.decompress(data[start:])), mode="r:")
    for member in tar.getmembers():
        name = member.name.lstrip("./")
        if name in wanted or name.startswith("usr/lib/liblzma.so."):
            take(tar, member, name)
missing = [name for name in sorted(wanted) if name not in found]
if not any(name.startswith("usr/lib/liblzma.so.5.") for name in found):
    missing.append("usr/lib/liblzma.so.5.*")
if missing:
    sys.exit("fehlen im Overlay: " + ", ".join(missing))
PY
}

shopt -s nullglob
if [ "$#" -gt 1 ]; then
  echo "Aufruf: stick.sh [KARTENDATEI.img.xz]" >&2
  exit 1
fi
if [ "$#" -eq 1 ]; then
  card=$1
else
  sha=$(git -C "$ROOT" rev-parse --short=12 HEAD)
  card=$OUT/screeno-$sha.img.xz
fi
card=$(cd "$(dirname "$card")" && pwd)/$(basename "$card")
base=$(basename "$card")
case "$base" in
  screeno-????????????.img.xz)
    sha=${base#screeno-}
    sha=${sha%.img.xz}
    ;;
  *)
    echo "Name muss screeno-<stand>.img.xz sein: $base" >&2
    exit 1
    ;;
esac
sig=$OUT/screeno-$sha.img.xz.sig
pub=$OUT/screeno-$sha.pub
for f in "$card" "$sig" "$pub"; do
  if [ ! -s "$f" ]; then
    echo "Fehlt: $f. Zuerst image/build.sh ausführen." >&2
    exit 1
  fi
done

bash "$ROOT/image/stick/decide.sh" --test

rm -rf "$WORK"
mkdir -p "$WORK" "$OUT" "$CACHE" "$TREE" "$OVERLAY"
card_bytes=$(stat -c %s "$card")
if [ "$card_bytes" -ge $((4 * 1024 * 1024 * 1024 - 1)) ]; then
  echo "Die Kartendatei passt nicht auf ein FAT32. Der Stick kann sie nicht tragen." >&2
  exit 1
fi
need_space "$(dirname "$WORK")" $((card_bytes * 3 + 2147483648))
install_host_tools

printf 'screeno' > "$WORK/tiny"
xz -c "$WORK/tiny" > "$WORK/tiny.xz"
if [ "$(xz_uncompressed "$WORK/tiny.xz")" != 7 ]; then
  echo "xz -l --robot hat nicht die erwarteten Spalten." >&2
  exit 1
fi
want=$((TOTAL_SECTORS * 512))
got=$(xz_uncompressed "$card")
if [ "$got" != "$want" ]; then
  echo "Kartendatei ist $got Byte groß, erwartet $want." >&2
  exit 1
fi
openssl dgst -sha256 -verify "$pub" -signature "$sig" "$card"

echo "Lade Alpine"
fetch "$ALPINE_URL" "$ALPINE_NAME" "$ALPINE_SHA256"
fetch "$XZ_URL" "$XZ_NAME" "$XZ_SHA256"
fetch "$XZ_LIBS_URL" "$XZ_LIBS_NAME" "$XZ_LIBS_SHA256"
tar -xzf "$CACHE/$ALPINE_NAME" -C "$TREE"

for f in boot/vmlinuz-rpi boot/initramfs-rpi boot/modloop-rpi \
  bcm2712-rpi-5-b.dtb config.txt cmdline.txt; do
  if [ ! -f "$TREE/$f" ]; then
    echo "Alpine ohne $f" >&2
    exit 1
  fi
done
ossl=("$TREE"/apks/aarch64/openssl-*.apk)
ssl=("$TREE"/apks/aarch64/libssl3-*.apk)
crypto=("$TREE"/apks/aarch64/libcrypto3-*.apk)
if [ "${#ossl[@]}" -ne 1 ] || [ "${#ssl[@]}" -ne 1 ] || [ "${#crypto[@]}" -ne 1 ]; then
  echo "Alpine-Paket für openssl fehlt." >&2
  exit 1
fi

# Der Bootloader liest das aus config.txt, bevor er den USB-Start an einem
# schwächeren Netzteil verwirft.
if ! grep -q '^usb_max_current_enable=1$' "$TREE/config.txt"; then
  tmp=$(mktemp)
  {
    printf '%s\n' "usb_max_current_enable=1" "disable_splash=1"
    cat "$TREE/config.txt"
  } > "$tmp"
  mv "$tmp" "$TREE/config.txt"
fi
printf '%s\n' "usb_max_current_enable=1" "disable_splash=1" > "$TREE/usercfg.txt"
rewrite_cmdline "$TREE/cmdline.txt"

echo "Packe openssl und xz ins Alpine"
extract_tools "${ossl[0]}" "${ssl[0]}" "${crypto[0]}" \
  "$CACHE/$XZ_NAME" "$CACHE/$XZ_LIBS_NAME"
install -D -m 0755 "$ROOT/image/stick/screeno.start" "$OVERLAY/etc/local.d/screeno.start"
install -D -m 0644 "$ROOT/image/stick/inittab" "$OVERLAY/etc/inittab"
mkdir -p "$OVERLAY/etc/runlevels/default"
ln -s /etc/init.d/local "$OVERLAY/etc/runlevels/default/local"
tar --owner=0 --group=0 -C "$OVERLAY" -czf "$TREE/localhost.apkovl.tar.gz" etc usr

install -D -m 0755 "$ROOT/image/stick/write.sh" "$TREE/screeno/write.sh"
install -D -m 0755 "$ROOT/image/stick/decide.sh" "$TREE/screeno/decide.sh"
install -m 0644 "$ROOT/image/stick/Liesmich.txt" "$TREE/Liesmich.txt"
cp "$card" "$TREE/screeno.img.xz"
cp "$sig" "$TREE/screeno.img.xz.sig"
cp "$pub" "$TREE/screeno.pub"
printf '%s\n' "$want" > "$TREE/screeno.img.size"
# Die Pakete stecken im Alpine. Auf dem Stick liegen nur die Startdateien.
rm -rf "$TREE/apks"

echo "Prüfe die Stick-Dateien"
bash "$ROOT/image/stick-check.sh" "$TREE"
rm -rf "$STICK"
mkdir -p "$OUT"
cp -a "$TREE"/. "$STICK/"
echo "Fertig: $STICK"
ls -lh "$STICK"
