#!/bin/sh
# Hängt die Datenpartition ein und vergrößert sie auf den Rest der Karte.
# Die Systempartitionen bleiben, wie das Image sie angelegt hat.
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

if command -v parted >/dev/null 2>&1; then
  # -s bricht ab, sobald parted wegen der eingehängten Partition fragt.
  # Die Antwort muss auf dem vorgetäuschten Terminal ankommen.
  printf 'yes\n' | parted ---pretend-input-tty "$disk" resizepart "$part" 100% \
    || echo "screeno-data: Partition $part wurde nicht vergrößert" >&2
fi
resize2fs "$src" || echo "screeno-data: Dateisystem bleibt bei der Imagegröße" >&2
exit 0
