#!/bin/sh
# Läuft im Alpine auf dem Pi. Prüft die Signatur und schreibt die Kartendatei
# auf die SD-Karte, wenn die Version auf der Systempartition abweicht oder die
# Karte nicht mehr startet und Screeno dort nicht eingerichtet ist.
# Steckt beim Start keine Karte, fordert der Bildschirm auf, eine einzulegen,
# und wartet, bis das Gerät sie erkennt.
set -eu

root=${1:?}
here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
# shellcheck disable=SC1091
. "$here/decide.sh"

ok=0
started=0
hold() {
  while true; do
    sleep 3600
  done
}
say() {
  printf '%s\n' "$1"
  printf '%s\n' "$1" > /dev/tty1 2>/dev/null || true
  printf '%s\n' "$1" > /dev/console 2>/dev/null || true
}
show_progress() {
  printf '\rGeschrieben: %s %%   ' "$1" > /dev/tty1 2>/dev/null || true
  printf '\rGeschrieben: %s %%   ' "$1" > /dev/console 2>/dev/null || true
}
end_progress() {
  printf '\n' > /dev/tty1 2>/dev/null || true
  printf '\n' > /dev/console 2>/dev/null || true
}
watch_progress() {
  local before now bytes pct shown
  before=$1
  shown=-1
  while true; do
    now=$(awk '{ print $7 }' "/sys/class/block/${CARD##*/}/stat")
    bytes=$(( (now - before) * 512 ))
    if [ "$bytes" -lt 0 ]; then
      bytes=0
    fi
    if [ "$bytes" -gt "$need" ]; then
      bytes=$need
    fi
    pct=$((bytes * 100 / need))
    if [ "$pct" -ne "$shown" ]; then
      show_progress "$pct"
      shown=$pct
    fi
    sleep 1
  done
}
stop() {
  say "$1"
  ok=1
  hold
}
trap 'if [ "$ok" -ne 1 ]; then if [ "$started" -eq 1 ]; then say "Das Schreiben ist fehlgeschlagen. Die Karte ist unvollständig."; else say "Abbruch. Es wurde nichts geschrieben."; fi; fi; hold' EXIT

is_version() {
  [ "${#1}" -eq 12 ] || return 1
  case "$1" in
    *[!0-9a-f]*) return 1 ;;
  esac
  return 0
}

if ! (set -o pipefail) 2>/dev/null; then
  stop "Abbruch: die Shell meldet einen Fehler in der Pipeline nicht."
fi
set -o pipefail

modprobe ext4 2>/dev/null || true
modprobe vfat 2>/dev/null || true
mdev -s 2>/dev/null || true

if ! command -v openssl >/dev/null 2>&1 || ! command -v xz >/dev/null 2>&1; then
  stop "Auf dem Stick fehlen openssl oder xz."
fi

for name in screeno.img.xz screeno.img.xz.sig screeno.pub screeno.img.size screeno.version; do
  if [ ! -f "$root/$name" ]; then
    stop "Die Datei $name fehlt auf dem Stick."
  fi
done
stick_ver=$(tr -d '[:space:]' < "$root/screeno.version")
if ! is_version "$stick_ver"; then
  stop "Die Version auf dem Stick fehlt."
fi

CARD=/dev/mmcblk0
src=$(awk -v m="$root" '$2==m {print $1; exit}' /proc/mounts)
case "$src" in
  /dev/mmcblk0*) stop "Das laufende System liegt auf der Karte. Sie bleibt unverändert." ;;
esac

# Der Bootloader hat den Stick schon gewählt. Die Karte darf danach kommen,
# auch wenn sie selbst Startdateien hat. Die Größe muss stehen, und die
# Partitionen müssen fertig gelesen sein, bevor entschieden wird.
wait_for_card() {
  local disk waited size count prev stable part
  disk=${CARD##*/}
  say "Bitte eine SD-Karte einlegen."
  while [ ! -b "$CARD" ]; do
    mdev -s 2>/dev/null || true
    sleep 1
  done
  waited=0
  while [ "$waited" -lt 30 ]; do
    mdev -s 2>/dev/null || true
    size=$(cat "/sys/class/block/$disk/size" 2>/dev/null || echo 0)
    case "$size" in
      ''|*[!0-9]*) size=0 ;;
    esac
    if [ "$size" -gt 0 ]; then
      break
    fi
    waited=$((waited + 1))
    sleep 1
  done
  prev=-1
  stable=0
  waited=0
  while [ "$waited" -lt 15 ]; do
    mdev -s 2>/dev/null || true
    count=0
    for part in /sys/class/block/"$disk"/"$disk"p*; do
      if [ -e "$part" ]; then
        count=$((count + 1))
      fi
    done
    if [ "$count" -eq "$prev" ]; then
      stable=$((stable + 1))
    else
      stable=0
    fi
    prev=$count
    if [ "$stable" -ge 2 ]; then
      if [ "$count" -gt 0 ] || [ "$waited" -ge 4 ]; then
        return 0
      fi
    fi
    waited=$((waited + 1))
    sleep 1
  done
}

if [ ! -b "$CARD" ]; then
  wait_for_card
fi

card=0
boot=0
identity=0
layout=0
data_ok=1
fits=0
ver_found=0
ver_same=0
ver_part=2
if [ -b "$CARD" ]; then
  card=1
  disk=$(screeno_disk_id "$CARD")
  if [ -z "$disk" ]; then
    stop "Die Partitionstabelle ließ sich nicht lesen. Die Karte bleibt unverändert."
  fi
  if [ "$disk" = "5cee0001" ] && [ -b "${CARD}p4" ]; then
    layout=1
  fi
  need=$(tr -d '[:space:]' < "$root/screeno.img.size")
  case "$need" in
    ''|*[!0-9]*) stop "Die Größe der Kartendatei fehlt." ;;
  esac
  sectors=$(cat /sys/class/block/mmcblk0/size)
  if [ $((sectors * 512)) -ge "$need" ]; then
    fits=1
  fi
  mnt=$(mktemp -d)
  p1_dir=
  p1_owned=0
  if [ -b "${CARD}p1" ]; then
    p1_dir=$(awk -v dev="${CARD}p1" '$1==dev { print $2; exit }' /proc/mounts)
    if [ -z "$p1_dir" ] && mount -o ro -t vfat "${CARD}p1" "$mnt" 2>/dev/null; then
      p1_dir=$mnt
      p1_owned=1
    fi
  fi
  if [ -n "$p1_dir" ] && [ -f "$p1_dir/config.txt" ]; then
    set -- "$p1_dir"/kernel*.img "$p1_dir"/vmlinuz* "$p1_dir"/boot/vmlinuz*
    for kernel in "$@"; do
      if [ -f "$kernel" ]; then
        boot=1
        break
      fi
    done
  fi
  if [ -n "$p1_dir" ] && [ -f "$p1_dir/screeno.slot" ]; then
    case "$(tr -d '[:space:]' < "$p1_dir/screeno.slot")" in
      B) ver_part=3 ;;
    esac
  fi
  if [ "$p1_owned" -eq 1 ]; then
    umount "$mnt" || true
  fi
  n=1
  while [ -b "${CARD}p$n" ]; do
    dev=${CARD}p$n
    dir=$(awk -v d="$dev" '$1==d { print $2; exit }' /proc/mounts)
    owned=0
    if [ -z "$dir" ]; then
      if mount -o ro -t ext4 "$dev" "$mnt" 2>/dev/null; then
        dir=$mnt
        owned=1
      elif [ "$n" -eq 4 ] && [ "$layout" -eq 1 ]; then
        data_ok=0
      fi
    fi
    if [ -n "$dir" ] && [ -f "$dir/device.json" ]; then
      identity=1
    fi
    if [ "$n" -eq "$ver_part" ] && [ -n "$dir" ] && [ -f "$dir/usr/share/screeno/build.env" ]; then
      card_ver=$(awk -F= '$1=="GIT" { gsub(/[[:space:]]/, "", $2); print $2; exit }' \
        "$dir/usr/share/screeno/build.env")
      if is_version "$card_ver"; then
        ver_found=1
        if [ "$card_ver" = "$stick_ver" ]; then
          ver_same=1
        fi
      fi
    fi
    if [ "$owned" -eq 1 ]; then
      umount "$mnt" || true
    fi
    n=$((n + 1))
    [ "$n" -le 16 ] || break
  done
  rmdir "$mnt" 2>/dev/null || true
fi

choice=$(screeno_decide "$card" "$boot" "$identity" "$layout" "$data_ok" "$fits" "$ver_found" "$ver_same")
case "$choice" in
  nocard) stop "Die Karte ist nicht mehr im Gerät. Es wurde nichts geschrieben." ;;
  boot)
    if [ "$ver_same" -eq 1 ]; then
      stop "Die Karte hat schon diese Version. Sie bleibt unverändert."
    fi
    stop "Die Karte startet noch. Sie bleibt unverändert."
    ;;
  setup)
    if [ "$ver_same" -eq 1 ]; then
      stop "Die Karte hat schon diese Version. Sie bleibt unverändert."
    fi
    stop "Auf der Karte ist Screeno schon eingerichtet. Sie wird nicht neu beschrieben."
    ;;
  unreadable) stop "Die Datenpartition ließ sich nicht lesen. Die Karte bleibt unverändert." ;;
  small) stop "Die Karte ist zu klein für die Kartendatei." ;;
  write) ;;
  *) stop "Die Karte wurde nicht beschrieben." ;;
esac

if ! openssl dgst -sha256 -verify "$root/screeno.pub" \
  -signature "$root/screeno.img.xz.sig" "$root/screeno.img.xz"; then
  stop "Die Signatur der Kartendatei ist ungültig. Es wurde nichts geschrieben."
fi
got=$(xz -l --robot "$root/screeno.img.xz" | awk -F '\t' '$1=="totals" { print $5 }')
if [ "$got" != "$need" ]; then
  stop "Die Kartendatei ist unvollständig. Es wurde nichts geschrieben."
fi

if [ "$ver_found" -eq 1 ]; then
  say "Die Version auf der Karte ist eine andere. Die Karte wird beschrieben. Das Gerät eingeschaltet lassen."
else
  say "Die Karte wird beschrieben. Das Gerät eingeschaltet lassen."
fi
for mp in $(awk '$1 ~ /^\/dev\/mmcblk0/ { print $2 }' /proc/mounts); do
  umount "$mp" 2>/dev/null || umount -l "$mp" 2>/dev/null || true
done
started=1
before=$(awk '{ print $7 }' "/sys/class/block/${CARD##*/}/stat")
watch_progress "$before" &
watcher=$!
set +e
xz -d -c "$root/screeno.img.xz" | dd of="$CARD" bs=4194304 conv=fsync
rc=$?
set -e
kill "$watcher" 2>/dev/null || true
wait "$watcher" 2>/dev/null || true
if [ "$rc" -eq 0 ]; then
  show_progress 100
fi
end_progress
[ "$rc" -eq 0 ] || exit "$rc"
sync
ok=1
say "Fertig. Den Stick abziehen und das Gerät neu starten."
hold
