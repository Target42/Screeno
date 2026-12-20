#!/bin/sh
# Läuft im Alpine auf dem Pi. Prüft die Signatur und schreibt die Kartendatei
# auf die SD-Karte, wenn die Karte nicht mehr startet und Screeno dort nicht
# eingerichtet ist. Weicht die Version ab und lässt sich die Datenpartition
# lesen, schreibt er nur Boot und die Systempartitionen. Kopplung und Daten
# bleiben.
# Steckt beim Start keine Karte, fordert der Bildschirm auf, eine einzulegen,
# und wartet, bis das Gerät sie erkennt.
set -eu

root=${1:?}
here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
# shellcheck disable=SC1091
. "$here/decide.sh"

ok=0
started=0
p4saved=
hold() {
  while true; do
    sleep 3600
  done
}
# cmdline setzt console=tty1. Die Konsole und die Standardausgabe sind
# dann derselbe Bildschirm. Ein zweites Schreiben wiederholt jede Zeile.
# Der Fortschritt fällt dabei nicht auf, weil der Wagenrücklauf sie überdeckt.
if [ -w /dev/tty1 ]; then
  screen=/dev/tty1
elif [ -w /dev/console ]; then
  screen=/dev/console
else
  screen=/dev/stdout
fi
say() {
  printf '%s\n' "$1" > "$screen" 2>/dev/null || printf '%s\n' "$1"
}
show_progress() {
  printf '\rGeschrieben: %s %%   ' "$1" > "$screen" 2>/dev/null \
    || printf '\rGeschrieben: %s %%   ' "$1"
}
end_progress() {
  printf '\n' > "$screen" 2>/dev/null || printf '\n'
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
# Der Eintrag der Datenpartition im MBR. Das Image enthält die kleine
# Partition aus dem Build. Eine Karte, die schon lief, hat sie vergrößert.
restore_p4() {
  ent=${p4saved:-}
  if [ -z "$ent" ] || [ ! -f "$ent" ]; then
    return 0
  fi
  if dd if="$ent" of="$CARD" bs=1 seek=494 count=16 conv=notrunc,fsync 2>/dev/null; then
    rm -f "$ent"
    p4saved=
    return 0
  fi
  return 1
}
trap 'restore_p4 || true; if [ "$ok" -ne 1 ]; then if [ "$started" -eq 1 ]; then say "Das Schreiben ist fehlgeschlagen. Die Karte ist unvollständig."; else say "Abbruch. Es wurde nichts geschrieben."; fi; fi; hold' EXIT

is_version() {
  screeno_hex12 "$1"
}

part_num() {
  f="/sys/class/block/${CARD##*/}p$1/$2"
  if [ ! -r "$f" ]; then
    return 1
  fi
  v=$(tr -d '[:space:]' < "$f")
  case "$v" in
    ''|*[!0-9]*) return 1 ;;
  esac
  printf '%s\n' "$v"
}

# Prüft, dass Boot und die Systempartitionen der Karte zur Kartendatei passen,
# und merkt sich den Eintrag der Datenpartition.
prepare_keep() {
  local mbr ent bytes extract_rc got_s got_n fit
  img_bytes=$need
  mbr=$(mktemp)
  set +e
  set +o pipefail
  # Ohne fullblock zählt dd jeden kurzen Pipe-Read als ganzen Block.
  xz -d -c "$root/screeno.img.xz" 2>/dev/null | dd of="$mbr" bs=512 count=1 iflag=fullblock conv=fsync >/dev/null 2>&1
  extract_rc=$?
  set -e
  set -o pipefail
  bytes=$(wc -c < "$mbr" | tr -d '[:space:]')
  if [ "$extract_rc" -ne 0 ] || [ "$bytes" -ne 512 ]; then
    stop "Die Partitionen der Kartendatei ließen sich nicht lesen. Es wurde nichts geschrieben."
  fi
  line=$(screeno_mbr_part "$mbr" 1) || stop "Die Partitionen der Kartendatei ließen sich nicht lesen. Es wurde nichts geschrieben."
  i1s=${line%% *}
  i1n=${line#* }
  line=$(screeno_mbr_part "$mbr" 2) || stop "Die Partitionen der Kartendatei ließen sich nicht lesen. Es wurde nichts geschrieben."
  i2s=${line%% *}
  i2n=${line#* }
  line=$(screeno_mbr_part "$mbr" 3) || stop "Die Partitionen der Kartendatei ließen sich nicht lesen. Es wurde nichts geschrieben."
  i3s=${line%% *}
  i3n=${line#* }
  line=$(screeno_mbr_part "$mbr" 4) || stop "Die Partitionen der Kartendatei ließen sich nicht lesen. Es wurde nichts geschrieben."
  i4s=${line%% *}
  i4n=${line#* }
  c1s=$(part_num 1 start) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  c1n=$(part_num 1 size) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  c2s=$(part_num 2 start) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  c2n=$(part_num 2 size) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  c3s=$(part_num 3 start) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  c3n=$(part_num 3 size) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  c4s=$(part_num 4 start) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  c4n=$(part_num 4 size) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  fit=$(screeno_layout_ok "$c1s" "$c1n" "$c2s" "$c2n" "$c3s" "$c3n" "$c4s" "$c4n" \
    "$i1s" "$i1n" "$i2s" "$i2n" "$i3s" "$i3n" "$i4s" "$i4n") \
    || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  if [ "$fit" != yes ]; then
    stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  fi
  prefix=$((i4s * 512))
  if [ "$prefix" -le 0 ] || [ "$prefix" -ge "$img_bytes" ]; then
    stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  fi
  bs=1048576
  if [ $((prefix % bs)) -ne 0 ]; then
    bs=512
  fi
  count=$((prefix / bs))
  if [ "$count" -le 0 ]; then
    stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  fi
  ent=$(mktemp)
  dd if="$CARD" of="$ent" bs=1 skip=494 count=16 conv=fsync 2>/dev/null \
    || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  bytes=$(wc -c < "$ent" | tr -d '[:space:]')
  if [ "$bytes" -ne 16 ]; then
    rm -f "$ent"
    stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  fi
  got_s=$(screeno_u32 "$ent" 8) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  got_n=$(screeno_u32 "$ent" 12) || stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  if [ "$got_s" != "$c4s" ] || [ "$got_n" != "$c4n" ]; then
    rm -f "$ent"
    stop "Die Partitionen passen nicht zur Kartendatei. Die Karte bleibt unverändert."
  fi
  p4saved=$ent
  rm -f "$mbr"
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
stick_release=
stick_built=
if [ -f "$root/screeno.release" ]; then
  stick_release=$(tr -d '[:space:]' < "$root/screeno.release")
fi
if [ -f "$root/screeno.built" ]; then
  stick_built=$(tr -d '[:space:]' < "$root/screeno.built")
fi
# Die Marke im Abbild gilt. Eine ältere Versionsdatei daneben verdeckt sie nicht.
if xz_ver=$(screeno_xz_version "$root/screeno.img.xz" || true); then
  if is_version "$xz_ver"; then
    stick_ver=$xz_ver
  fi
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
boot_ver=
boot_release=
boot_built=
env_ver=
env_release=
env_built=
card_ver=
card_release=
card_built=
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
  boot_ver=
  if [ -n "$p1_dir" ] && [ -f "$p1_dir/screeno.version" ]; then
    boot_ver=$(tr -d '[:space:]' < "$p1_dir/screeno.version")
  fi
  if [ -n "$p1_dir" ] && [ -f "$p1_dir/screeno.release" ]; then
    boot_release=$(tr -d '[:space:]' < "$p1_dir/screeno.release")
  fi
  if [ -n "$p1_dir" ] && [ -f "$p1_dir/screeno.built" ]; then
    boot_built=$(tr -d '[:space:]' < "$p1_dir/screeno.built")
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
      env_ver=$(awk -F= '$1=="GIT" { gsub(/[[:space:]]/, "", $2); print $2; exit }' \
        "$dir/usr/share/screeno/build.env")
      env_release=$(awk -F= '$1=="RELEASE" { gsub(/[[:space:]]/, "", $2); print $2; exit }' \
        "$dir/usr/share/screeno/build.env")
      env_built=$(awk -F= '$1=="BUILT" { gsub(/[[:space:]]/, "", $2); print $2; exit }' \
        "$dir/usr/share/screeno/build.env")
    fi
    if [ "$owned" -eq 1 ]; then
      umount "$mnt" || true
    fi
    n=$((n + 1))
    [ "$n" -le 16 ] || break
  done
  rmdir "$mnt" 2>/dev/null || true
  card_stamp=$(screeno_image_version "$CARD" || true)
  if is_version "$card_stamp"; then
    card_ver=$card_stamp
  elif is_version "$boot_ver"; then
    card_ver=$boot_ver
  elif is_version "$env_ver"; then
    card_ver=$env_ver
  fi
  if is_version "$card_ver"; then
    ver_found=1
  fi
  # Der Stempel sitzt am Anfang der Karte. Ein abgebrochener Schreibvorgang
  # setzt ihn schon, während Boot oder das laufende System noch alt sind.
  # Gleich ist der Stand nur, wenn Stempel, startfähiger Boot und das
  # laufende System zum Stick passen.
  sys_ver=
  if is_version "$env_ver"; then
    sys_ver=$env_ver
  elif is_version "$boot_ver"; then
    sys_ver=$boot_ver
  fi
  if [ "$boot" -eq 1 ] && is_version "$card_ver" && [ "$card_ver" = "$stick_ver" ] \
    && is_version "$sys_ver" && [ "$sys_ver" = "$stick_ver" ]; then
    ver_same=1
  fi
  if screeno_release_ok "$env_release"; then
    card_release=$env_release
    card_built=$env_built
  elif screeno_release_ok "$boot_release"; then
    card_release=$boot_release
    card_built=$boot_built
  fi
fi

stick_label=$(screeno_stand_label "$stick_release" "$stick_built" "$stick_ver")
if [ "$ver_found" -eq 1 ]; then
  card_label=$(screeno_stand_label "$card_release" "$card_built" "$card_ver")
  say "Stick $stick_label, Karte $card_label."
else
  say "Stick $stick_label, Karte ohne Version."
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
  write|keep) ;;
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

if [ "$choice" = keep ]; then
  prepare_keep
  need=$prefix
fi

if [ "$choice" = keep ]; then
  if [ "$ver_found" -eq 1 ]; then
    say "Die Version auf der Karte ist eine andere. Boot und System werden neu geschrieben. Kopplung und Daten bleiben. Das Gerät eingeschaltet lassen."
  else
    say "Die Version auf der Karte fehlt. Boot und System werden neu geschrieben. Kopplung und Daten bleiben. Das Gerät eingeschaltet lassen."
  fi
elif [ "$ver_found" -eq 1 ]; then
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
if [ "$choice" = keep ]; then
  set +o pipefail
  # count gilt sonst für Pipe-Reads, nicht für volle Blöcke. Dann endet
  # das Schreiben nach wenigen Prozent, obwohl dd ohne Fehler zurückkommt.
  xz -d -c "$root/screeno.img.xz" 2>/dev/null | dd of="$CARD" bs="$bs" count="$count" iflag=fullblock conv=fsync
  rc=$?
  set -o pipefail
else
  xz -d -c "$root/screeno.img.xz" | dd of="$CARD" bs=4194304 conv=fsync
  rc=$?
fi
set -e
if [ "$choice" = keep ]; then
  if [ "$rc" -eq 0 ]; then
    after=$(awk '{ print $7 }' "/sys/class/block/${CARD##*/}/stat")
    case "$after" in
      ''|*[!0-9]*) rc=1 ;;
      *)
        if [ $((after - before)) -ne $((prefix / 512)) ]; then
          rc=1
        fi
        ;;
    esac
  fi
  restore_p4 || rc=1
fi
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
