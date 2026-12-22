#!/bin/bash
# Stellt die Dateien zusammen, die auf den USB-Stick kopiert werden.
#
# Läuft auf Linux mit Root. Die Kartendatei kommt aus image/build.sh.
# Aufruf: stick.sh [pi4|pi5|image/out/screeno-<stand>-pi4.img.xz]
# Ohne Argument entstehen beide Sticks.
# Ergebnis: image/out/stick-pi4/ und image/out/stick-pi5/
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
# shellcheck disable=SC1091
source "$ROOT/image/layout.env"
# shellcheck disable=SC1091
source "$ROOT/image/stick.lock"
# shellcheck disable=SC1091
source "$ROOT/image/board.sh"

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
  # Keine feste Auflösung. Ein Hochkant-Display nimmt 1920×1080 nicht an,
  # und der Bildschirm bleibt schwarz, obwohl der Stick läuft.
  line=$(printf '%s' "$line" | sed -E 's/(^| )quiet( |$)/ /g; s/(^| )video=[^ ]*( |$)/ /g')
  for tok in modules=loop,squashfs,sd-mod,usb-storage console=tty1 consoleblank=0 \
    vt.global_cursor_default=0 logo.nologo \
    init=/sbin/screeno-init; do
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

seed_overlay() {
  python3 - "$OVERLAY" "$@" <<'PY'
import gzip, io, os, shutil, sys, tarfile

overlay = sys.argv[1]
repo = sys.argv[2]
extra = sys.argv[3:]
need = [
    "bin/busybox",
    "bin/sh",
    "lib/ld-musl-aarch64.so.1",
    "sbin/openrc",
    "sbin/getty",
    "usr/bin/md5sum",
    "usr/bin/openssl",
    "usr/bin/xz",
    "usr/lib/libcrypto.so.3",
    "usr/lib/libssl.so.3",
]

def open_apk(path):
    data = open(path, "rb").read()
    start = data.find(b"\x1f\x8b")
    if start < 0:
        sys.exit("apk ohne gzip: " + path)
    return tarfile.open(fileobj=io.BytesIO(gzip.decompress(data[start:])), mode="r:")

def clear(dest):
    if not os.path.lexists(dest):
        return
    if os.path.isdir(dest) and not os.path.islink(dest):
        shutil.rmtree(dest)
    else:
        os.remove(dest)

def place(tar, member):
    name = member.name.lstrip("./")
    if not name or name.startswith("/") or ".." in name.split("/"):
        sys.exit("unsicherer pfad: " + member.name)
    if "/" not in name and name.startswith("."):
        return
    if name == "etc/apk" or name.startswith("etc/apk/"):
        return
    if not (member.isdir() or member.isfile() or member.issym() or member.islnk()):
        return
    dest = os.path.join(overlay, name)
    if member.isdir():
        os.makedirs(dest, exist_ok=True)
        return
    parent = os.path.dirname(dest)
    if parent:
        os.makedirs(parent, exist_ok=True)
    clear(dest)
    if member.issym():
        os.symlink(member.linkname, dest)
        return
    src = tar.extractfile(member)
    if src is None:
        sys.exit("leer: " + name)
    with open(dest, "wb") as out:
        out.write(src.read())
    os.chmod(dest, member.mode & 0o777)

def index_packages():
    raw = open(os.path.join(repo, "APKINDEX.tar.gz"), "rb").read()
    idx = tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz")
    text = idx.extractfile("APKINDEX").read().decode("utf-8")
    pkgs = {}
    cur = {}
    for line in text.splitlines():
        if not line:
            if "P" in cur:
                pkgs[cur["P"]] = cur
            cur = {}
            continue
        if len(line) > 2 and line[1] == ":":
            cur[line[0]] = line[2:]
    if "P" in cur:
        pkgs[cur["P"]] = cur
    return pkgs

def resolve(pkgs, token, provides):
    if token.startswith("!"):
        return []
    base = token
    for sep in ("=", "<", ">", "~"):
        if sep in base:
            base = base.split(sep, 1)[0]
    if base in pkgs:
        return [base]
    return provides.get(base, [])[:1]

pkgs = index_packages()
provides = {}
for name, pkg in pkgs.items():
    for item in pkg.get("p", "").split():
        provides.setdefault(item.split("=", 1)[0], []).append(name)
selected = []
stack = ["alpine-base", "openssl"]
while stack:
    name = stack.pop()
    if name in selected:
        continue
    if name not in pkgs:
        sys.exit("Paket fehlt im Index: " + name)
    selected.append(name)
    for token in pkgs[name].get("D", "").split():
        for dep in resolve(pkgs, token, provides):
            if dep not in selected:
                stack.append(dep)
paths = []
for name in selected:
    filename = name + "-" + pkgs[name]["V"] + ".apk"
    path = os.path.join(repo, filename)
    if not os.path.isfile(path):
        sys.exit("Paketdatei fehlt: " + filename)
    paths.append(path)
paths.extend(extra)
for path in paths:
    tar = open_apk(path)
    for member in tar.getmembers():
        place(tar, member)
# apk installiert beim Boot keine Pakete mehr und führt das BusyBox-Skript nicht aus.
# Ohne diese Links fehlen md5sum und die übrigen Befehle, die OpenRC erwartet.
paths_file = os.path.join(overlay, "etc", "busybox-paths.d", "busybox")
if not os.path.isfile(paths_file):
    sys.exit("busybox-paths fehlt")
for line in open(paths_file, encoding="utf-8"):
    rel = line.strip()
    if not rel or rel.startswith("#"):
        continue
    if rel.startswith("/") or ".." in rel.split("/"):
        sys.exit("unsicherer busybox-pfad: " + rel)
    dest = os.path.join(overlay, rel)
    if os.path.lexists(dest):
        continue
    parent = os.path.dirname(dest)
    if parent:
        os.makedirs(parent, exist_ok=True)
    os.symlink("/bin/busybox", dest)
os.makedirs(os.path.join(overlay, "run"), exist_ok=True)
os.makedirs(os.path.join(overlay, "tmp"), exist_ok=True)
missing = [name for name in need if not os.path.lexists(os.path.join(overlay, name))]
lzma_dir = os.path.join(overlay, "usr", "lib")
if not os.path.isdir(lzma_dir) or not any(
    name.startswith("liblzma.so.5") for name in os.listdir(lzma_dir)
):
    missing.append("usr/lib/liblzma.so.5")
if missing:
    sys.exit("fehlen im Overlay: " + ", ".join(missing))
PY
}

prepare_stick_boot() {
  local board=$1
  local prefix dtb tmp f
  prefix=$(board_dtb_prefix "$board")
  dtb=$(board_dtb "$board")
  find "$TREE" -maxdepth 1 -name '*.dtb' ! -name "${prefix}*.dtb" -delete
  for f in boot/vmlinuz-rpi boot/initramfs-rpi boot/modloop-rpi \
    "$dtb" config.txt cmdline.txt; do
    if [ ! -f "$TREE/$f" ]; then
      echo "Alpine ohne $f" >&2
      exit 1
    fi
  done
  if [ "$board" = pi5 ]; then
    # Der Bootloader liest das aus config.txt, bevor er den USB-Start an einem
    # schwächeren Netzteil verwirft.
    if ! grep -q '^usb_max_current_enable=1$' "$TREE/config.txt"; then
      tmp=$(mktemp)
      {
        printf '%s\n' "usb_max_current_enable=1"
        cat "$TREE/config.txt"
      } > "$tmp"
      mv "$tmp" "$TREE/config.txt"
    fi
    if ! grep -q '^disable_splash=1$' "$TREE/config.txt"; then
      printf '\n%s\n' "disable_splash=1" >> "$TREE/config.txt"
    fi
  else
    tmp=$(mktemp)
    grep -v '^usb_max_current_enable=' "$TREE/config.txt" > "$tmp" || true
    mv "$tmp" "$TREE/config.txt"
    if ! grep -q '^disable_splash=1$' "$TREE/config.txt"; then
      printf '\n%s\n' "disable_splash=1" >> "$TREE/config.txt"
    fi
  fi
  # Der Stick braucht nur die Textkonsole der Firmware. Der KMS-Treiber
  # liegt als Modul im Modloop und übernimmt HDMI, bevor er geladen ist.
  # Genau dann werden die gerade sichtbaren Bootmeldungen schwarz.
  {
    printf '%s\n' 'disable_splash=1'
    if [ "$board" = pi5 ]; then
      printf '%s\n' 'usb_max_current_enable=1'
    fi
  } > "$TREE/usercfg.txt"
}

# Release und Zeitpunkt liegen neben der Kartendatei. Fehlt die Datei und
# der Commit ist derselbe, entstehen sie aus image/release und Git.
read_stand() {
  local sha=$1 file head raw
  file=$OUT/screeno-$sha.stand
  if [ ! -f "$file" ]; then
    head=$(git -C "$ROOT" rev-parse --short=12 HEAD)
    if [ "$head" != "$sha" ]; then
      echo "Stand zur Version $sha fehlt: $file" >&2
      exit 1
    fi
    raw=$(tr -d '[:space:]' < "$ROOT/image/release")
    built=$(git -C "$ROOT" log -1 --format=%cI | tr -d '[:space:]')
    printf '%s\n%s\n' "$raw" "$built" > "$file"
  fi
  release=$(sed -n '1p' "$file" | tr -d '[:space:]')
  built=$(sed -n '2p' "$file" | tr -d '[:space:]')
  if [ -z "$release" ] || [ -z "$built" ]; then
    echo "Stand in $file ist unvollständig." >&2
    exit 1
  fi
}

assemble_stick() {
  local board=$1
  local card=$2
  local base sha sig pub card_bytes want got stick f release built
  board_ok "$board" || exit 1
  card=$(cd "$(dirname "$card")" && pwd)/$(basename "$card")
  base=$(basename "$card")
  case "$base" in
    screeno-????????????-pi4.img.xz|screeno-????????????-pi5.img.xz) ;;
    *)
      echo "Name muss screeno-<stand>-pi4.img.xz oder screeno-<stand>-pi5.img.xz sein: $base" >&2
      exit 1
      ;;
  esac
  sha=${base#screeno-}
  sha=${sha%-pi4.img.xz}
  sha=${sha%-pi5.img.xz}
  sig=$OUT/screeno-$sha-$board.img.xz.sig
  pub=$OUT/screeno-$sha.pub
  stick=$OUT/stick-$board
  for f in "$card" "$sig" "$pub"; do
    if [ ! -s "$f" ]; then
      echo "Fehlt: $f. Zuerst image/build.sh ausführen." >&2
      exit 1
    fi
  done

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

  echo "Lade Alpine für $(board_label "$board")"
  fetch "$ALPINE_URL" "$ALPINE_NAME" "$ALPINE_SHA256"
  fetch "$XZ_URL" "$XZ_NAME" "$XZ_SHA256"
  fetch "$XZ_LIBS_URL" "$XZ_LIBS_NAME" "$XZ_LIBS_SHA256"
  tar -xzf "$CACHE/$ALPINE_NAME" -C "$TREE"
  prepare_stick_boot "$board"

  shopt -s nullglob
  local ossl ssl crypto
  ossl=("$TREE"/apks/aarch64/openssl-*.apk)
  ssl=("$TREE"/apks/aarch64/libssl3-*.apk)
  crypto=("$TREE"/apks/aarch64/libcrypto3-*.apk)
  if [ "${#ossl[@]}" -ne 1 ] || [ "${#ssl[@]}" -ne 1 ] || [ "${#crypto[@]}" -ne 1 ]; then
    echo "Alpine-Paket für openssl fehlt." >&2
    exit 1
  fi

  # Der Start prüft nur, ob screeno-init ausführbar ist. Ausführen kann er es
  # erst, wenn /bin/busybox schon im neuen System liegt. Die Paketinstallation
  # beim Booten lässt die Datei nicht zurück.
  echo "Packe das Alpine-System ins Overlay"
  seed_overlay "$TREE/apks/aarch64" \
    "$CACHE/$XZ_NAME" "$CACHE/$XZ_LIBS_NAME"
  install -D -m 0755 "$ROOT/image/stick/screeno.start" "$OVERLAY/etc/local.d/screeno.start"
  install -D -m 0644 "$ROOT/image/stick/inittab" "$OVERLAY/etc/inittab"
  install -D -m 0755 "$ROOT/image/stick/screeno-init" "$OVERLAY/sbin/screeno-init"
  mkdir -p "$OVERLAY/etc/runlevels/default"
  : > "$OVERLAY/etc/.default_boot_services"
  ln -sfn /etc/init.d/local "$OVERLAY/etc/runlevels/default/local"
  # run muss mit. OpenRC bricht ab, wenn das Verzeichnis fehlt.
  find "$OVERLAY" -mindepth 1 -maxdepth 1 -printf '%f\n' > "$WORK/overlay-dirs"
  # shellcheck disable=SC2046
  tar --owner=0 --group=0 -C "$OVERLAY" -czf "$TREE/localhost.apkovl.tar.gz" \
    $(cat "$WORK/overlay-dirs")

  install -D -m 0755 "$ROOT/image/stick/write.sh" "$TREE/screeno/write.sh"
  install -D -m 0755 "$ROOT/image/stick/decide.sh" "$TREE/screeno/decide.sh"
  install -m 0644 "$ROOT/image/stick/Liesmich.txt" "$TREE/Liesmich.txt"
  printf '\n%s\n' "Dieses Image ist für den $(board_label "$board")." >> "$TREE/Liesmich.txt"
  printf '%s\n' "$board" > "$TREE/screeno.board"
  read_stand "$sha"
  printf '%s\n' "$release" > "$TREE/screeno.release"
  printf '%s\n' "$built" > "$TREE/screeno.built"
  cp "$card" "$TREE/screeno.img.xz"
  cp "$sig" "$TREE/screeno.img.xz.sig"
  cp "$pub" "$TREE/screeno.pub"
  printf '%s\n' "$want" > "$TREE/screeno.img.size"
  printf '%s\n' "$sha" > "$TREE/screeno.version"
  # Alpine baut das System beim Start aus diesen Paketen. Ohne sie fehlt /sbin/init.
  if [ ! -f "$TREE/apks/.boot_repository" ]; then
    echo "Alpine ohne Paketquelle." >&2
    exit 1
  fi
  rewrite_cmdline "$TREE/cmdline.txt"

  echo "Prüfe die Stick-Dateien"
  bash "$ROOT/image/stick-check.sh" "$TREE"
  rm -rf "$stick"
  mkdir -p "$OUT"
  cp -a "$TREE"/. "$stick/"
  if [ ! -f "$stick/apks/.boot_repository" ]; then
    echo "Alpine-Paketquelle fehlt nach dem Kopieren: $stick/apks/.boot_repository" >&2
    exit 1
  fi
  echo "Fertig: $stick"
  ls -lhA "$stick"
}

bash "$ROOT/image/stick/decide.sh" --test

if [ "$#" -eq 0 ]; then
  set -- pi4 pi5
fi
if [ "$#" -eq 1 ] && [ "$1" != pi4 ] && [ "$1" != pi5 ]; then
  card=$1
  base=$(basename "$card")
  case "$base" in
    *-pi4.img.xz) assemble_stick pi4 "$card" ;;
    *-pi5.img.xz) assemble_stick pi5 "$card" ;;
    *)
      echo "Aufruf: stick.sh [pi4|pi5|KARTENDATEI.img.xz]" >&2
      exit 1
      ;;
  esac
else
  sha=$(git -C "$ROOT" rev-parse --short=12 HEAD)
  for board in "$@"; do
    board_ok "$board" || exit 1
    assemble_stick "$board" "$OUT/screeno-$sha-$board.img.xz"
  done
fi
