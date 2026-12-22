#!/bin/sh
# Vergrößert die Datenpartition auf den Rest der Karte.
# Die Systempartitionen bleiben, wie das Image sie angelegt hat.
# parted schreibt bei leerem MBR eine neue Laufwerkskennung. Dann ändern
# sich alle PARTUUIDs, fstab findet Boot und Daten nicht mehr, und der
# Player startet nicht. Die Kennung bleibt deshalb erhalten.
set -eu

mp=/var/lib/screeno
if ! findmnt -n "$mp" >/dev/null 2>&1; then
  echo "screeno-data: $mp ist nicht eingehängt" >&2
  exit 1
fi

mkdir -p "$mp/nm"
chmod 700 "$mp/nm"

src=$(findmnt -n -o SOURCE "$mp")
disk=
part=
case "$src" in
  /dev/mmcblk*p[0-9]*|/dev/nvme*p[0-9]*)
    disk=${src%p*}
    part=${src##*p}
    ;;
  /dev/sd*[0-9])
    disk=$(printf '%s' "$src" | sed 's/[0-9]*$//')
    part=$(printf '%s' "$src" | sed 's/^[^0-9]*//')
    ;;
  *)
    echo "screeno-data: $src bleibt in der Größe aus dem Image" >&2
    exit 0
    ;;
esac

read_diskid() {
  dd if="$disk" bs=4 count=1 skip=110 status=none
}

if command -v parted >/dev/null 2>&1; then
  saved=/run/screeno-diskid
  now=/run/screeno-diskid.now
  if ! read_diskid > "$saved" || [ ! -s "$saved" ]; then
    echo "screeno-data: Laufwerkskennung ließ sich nicht lesen" >&2
    exit 1
  fi
  # -s bricht ab, sobald parted wegen der eingehängten Partition fragt.
  # Die Antwort muss auf dem vorgetäuschten Terminal ankommen.
  printf 'yes\n' | parted ---pretend-input-tty "$disk" resizepart "$part" 100% \
    || echo "screeno-data: Partition $part wurde nicht vergrößert" >&2
  read_diskid > "$now" || true
  if ! cmp -s "$saved" "$now"; then
    if ! dd if="$saved" of="$disk" bs=4 count=1 seek=110 conv=notrunc status=none; then
      echo "screeno-data: Laufwerkskennung ließ sich nicht zurückschreiben" >&2
      exit 1
    fi
    echo "screeno-data: Laufwerkskennung wiederhergestellt" >&2
    read_diskid > "$now" || true
    if ! cmp -s "$saved" "$now"; then
      echo "screeno-data: Laufwerkskennung ist nicht die aus dem Image" >&2
      exit 1
    fi
  fi
  rm -f "$saved" "$now"
  # Der Kernel muss die alte Kennung und die neue Partitionsgröße sehen.
  if command -v partx >/dev/null 2>&1; then
    partx -u "$disk" || true
  fi
  if command -v udevadm >/dev/null 2>&1; then
    udevadm settle || true
  fi
fi
resize2fs "$src" || echo "screeno-data: Dateisystem bleibt bei der Imagegröße" >&2
exit 0
