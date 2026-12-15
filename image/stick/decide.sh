#!/bin/sh
# Entscheidet, ob der Stick die SD-Karte beschreibt.
# Eine andere Version auf einer lesbaren Screeno-Datenpartition schreibt
# Boot und die Systempartitionen neu. Die Datenpartition bleibt.
# Dieselbe Version bleibt. Fehlt die Version, gilt dasselbe, solange die
# Datenpartition lesbar ist: der Stick hat dann etwas, das die Karte nicht
# ausweist. Eine andere startende Karte bleibt. Eine Screeno-Datenpartition,
# die sich nicht lesen lässt, bleibt ebenfalls.

screeno_decide() {
  if [ "$#" -ne 8 ]; then
    echo "decide: acht Werte" >&2
    return 2
  fi
  card=$1
  boot=$2
  identity=$3
  layout=$4
  data_ok=$5
  fits=$6
  found=$7
  same=$8
  for v in "$card" "$boot" "$identity" "$layout" "$data_ok" "$fits" "$found" "$same"; do
    case "$v" in
      0|1) ;;
      *) echo "decide: nur 0 oder 1" >&2; return 2 ;;
    esac
  done
  if [ "$card" -eq 0 ]; then
    echo nocard
    return 0
  fi
  if [ "$found" -eq 1 ] && [ "$same" -eq 1 ]; then
    if [ "$boot" -eq 1 ]; then
      echo boot
      return 0
    fi
    if [ "$identity" -eq 1 ]; then
      echo setup
      return 0
    fi
  fi
  if [ "$found" -eq 1 ] && [ "$same" -eq 0 ]; then
    if [ "$layout" -eq 1 ] && [ "$data_ok" -eq 0 ]; then
      echo unreadable
      return 0
    fi
    if [ "$fits" -eq 0 ]; then
      echo small
      return 0
    fi
    if [ "$layout" -eq 1 ] && [ "$data_ok" -eq 1 ]; then
      echo keep
      return 0
    fi
    echo write
    return 0
  fi
  # Screeno-Karte, Version fehlt oder ließ sich nicht lesen. Boot und System
  # trotzdem neu schreiben, die Datenpartition bleibt.
  if [ "$layout" -eq 1 ] && [ "$data_ok" -eq 1 ] && [ "$fits" -eq 1 ] && [ "$same" -eq 0 ]; then
    echo keep
    return 0
  fi
  if [ "$boot" -eq 1 ]; then
    echo boot
    return 0
  fi
  if [ "$identity" -eq 1 ]; then
    echo setup
    return 0
  fi
  if [ "$layout" -eq 1 ] && [ "$data_ok" -eq 0 ]; then
    echo unreadable
    return 0
  fi
  if [ "$fits" -eq 0 ]; then
    echo small
    return 0
  fi
  echo write
  return 0
}

# Start und Größe der MBR-Partition 1 bis 4, eine Zeile.
screeno_mbr_part() {
  n=$2
  case "$n" in
    1|2|3|4) ;;
    *) echo "mbr: partition 1 bis 4" >&2; return 2 ;;
  esac
  off=$((446 + (n - 1) * 16))
  start=$(screeno_u32 "$1" $((off + 8))) || return 1
  size=$(screeno_u32 "$1" $((off + 12))) || return 1
  printf '%s %s\n' "$start" "$size"
}

# Vier Byte little-endian an einem Offset, dezimal.
screeno_u32() {
  bytes=$(od -An -tx1 -j "$2" -N 4 "$1" 2>/dev/null || true)
  # shellcheck disable=SC2086
  set -- $bytes
  [ "$#" -eq 4 ] || return 1
  printf '%d\n' "0x$4$3$2$1"
}

# Karte und Kartendatei: je Start und Größe von Boot, System A, System B und Daten.
# Boot und beide Systempartitionen müssen gleich liegen.
# Die Datenpartition muss an derselben Stelle beginnen und mindestens so groß sein.
screeno_layout_ok() {
  if [ "$#" -ne 16 ]; then
    echo "layout: sechzehn Werte" >&2
    return 2
  fi
  for v in "$@"; do
    case "$v" in
      ''|*[!0-9]*) echo "layout: nur Zahlen" >&2; return 2 ;;
    esac
  done
  c1s=$1 c1n=$2 c2s=$3 c2n=$4 c3s=$5 c3n=$6 c4s=$7 c4n=$8
  i1s=$9 i1n=${10} i2s=${11} i2n=${12} i3s=${13} i3n=${14} i4s=${15} i4n=${16}
  if [ "$i1n" -eq 0 ] || [ "$i2n" -eq 0 ] || [ "$i3n" -eq 0 ] || [ "$i4n" -eq 0 ]; then
    echo no
    return 0
  fi
  if [ "$i1s" -eq 0 ]; then
    echo no
    return 0
  fi
  if [ "$c1s" != "$i1s" ] || [ "$c1n" != "$i1n" ] \
    || [ "$c2s" != "$i2s" ] || [ "$c2n" != "$i2n" ] \
    || [ "$c3s" != "$i3s" ] || [ "$c3n" != "$i3n" ] \
    || [ "$c4s" != "$i4s" ]; then
    echo no
    return 0
  fi
  if [ "$c4n" -lt "$i4n" ]; then
    echo no
    return 0
  fi
  if [ $((i1s + i1n)) -gt "$i2s" ] || [ $((i2s + i2n)) -gt "$i3s" ] \
    || [ $((i3s + i3n)) -gt "$i4s" ]; then
    echo no
    return 0
  fi
  echo yes
  return 0
}

# Acht Hex-Zeichen der MBR-Kennung an Offset 440, oder leer wenn sie fehlt.
screeno_disk_id() {
  bytes=$(od -An -tx1 -j440 -N4 "$1" 2>/dev/null || true)
  # shellcheck disable=SC2086
  set -- $bytes
  [ "$#" -eq 4 ] || return 0
  printf '%s%s%s%s\n' "$4" "$3" "$2" "$1" | tr 'ABCDEF' 'abcdef'
}

# Zwölf kleine Hexzeichen, die Git-Kurzform der Version.
screeno_hex12() {
  [ "${#1}" -eq 12 ] || return 1
  case "$1" in
    *[!0-9a-f]*) return 1 ;;
  esac
  return 0
}

# Version aus Sektor 1. Die Marke steht vor der ersten Partition, damit der
# Stick sie lesen kann, ohne die Systempartition einzuhängen.
screeno_image_version() {
  local tmp magic ver
  tmp=$(mktemp)
  if ! dd if="$1" of="$tmp" bs=512 skip=1 count=1 2>/dev/null; then
    rm -f "$tmp"
    return 1
  fi
  magic=$(dd if="$tmp" bs=1 count=10 2>/dev/null || true)
  ver=$(dd if="$tmp" bs=1 skip=10 count=12 2>/dev/null || true)
  rm -f "$tmp"
  [ "$magic" = "SCREENOVER" ] || return 1
  screeno_hex12 "$ver" || return 1
  printf '%s\n' "$ver"
}

# Dieselbe Marke aus den ersten zwei Sektoren einer xz-Kartendatei.
screeno_xz_version() {
  local tmp pipe rc
  tmp=$(mktemp)
  pipe=0
  case $(set -o | awk '$1=="pipefail" { print $2 }') in
    on) pipe=1; set +o pipefail ;;
  esac
  # xz endet mit SIGPIPE, sobald die zwei Sektoren da sind.
  xz -d -c "$1" 2>/dev/null | dd of="$tmp" bs=512 count=2 2>/dev/null || true
  if [ "$pipe" -eq 1 ]; then
    set -o pipefail
  fi
  screeno_image_version "$tmp"
  rc=$?
  rm -f "$tmp"
  return "$rc"
}

if [ "${0##*/}" = "decide.sh" ]; then
  if [ "${1:-}" = "--test" ]; then
    fail=0
    expect() {
      got=$(screeno_decide "$2" "$3" "$4" "$5" "$6" "$7" "$8" "$9") || fail=1
      if [ "$got" != "$1" ]; then
        echo "decide $2 $3 $4 $5 $6 $7 $8 $9 ergab $got, erwartet $1" >&2
        fail=1
      fi
    }
    expect nocard 0 1 1 1 0 0 0 0
    expect boot 1 1 1 1 0 0 0 0
    expect setup 1 0 1 1 0 0 0 0
    expect unreadable 1 0 0 1 0 1 0 0
    expect small 1 0 0 0 1 0 0 0
    expect small 1 0 0 1 1 0 0 0
    expect write 1 0 0 0 1 1 0 0
    expect keep 1 0 0 1 1 1 0 0
    expect keep 1 1 1 1 1 1 0 0
    expect keep 1 1 1 1 1 1 1 0
    expect keep 1 0 1 1 1 1 1 0
    expect keep 1 0 0 1 1 1 1 0
    expect write 1 1 0 0 1 1 1 0
    expect small 1 0 0 1 1 0 1 0
    expect boot 1 1 0 0 1 1 1 1
    expect setup 1 0 1 1 1 1 1 1
    expect boot 1 1 0 0 1 1 0 1
    expect unreadable 1 1 1 1 0 1 1 0
    expect small 1 0 0 0 1 0 1 0
    if screeno_decide 1 0 0 0 1 >/dev/null 2>&1; then
      echo "decide hat zu wenige Werte akzeptiert" >&2
      fail=1
    fi
    if screeno_decide 2 0 0 0 1 1 0 0 >/dev/null 2>&1; then
      echo "decide hat einen ungültigen Wert akzeptiert" >&2
      fail=1
    fi
    tmp=$(mktemp)
    dd if=/dev/zero of="$tmp" bs=440 count=1 >/dev/null 2>&1
    printf '\001\000\356\134' >> "$tmp"
    id=$(screeno_disk_id "$tmp")
    if [ "$id" != "5cee0001" ]; then
      echo "Plattenkennung ergab ${id:-leer}, erwartet 5cee0001" >&2
      fail=1
    fi
    short=$(mktemp)
    printf 'x' > "$short"
    if [ -n "$(screeno_disk_id "$short")" ]; then
      echo "zu kurze Platte lieferte eine Kennung" >&2
      fail=1
    fi
    rm -f "$tmp" "$short"
    layout_is() {
      got=$(screeno_layout_ok \
        "$2" "$3" "$4" "$5" "$6" "$7" "$8" "$9" \
        "${10}" "${11}" "${12}" "${13}" "${14}" "${15}" "${16}" "${17}") || fail=1
      if [ "$got" != "$1" ]; then
        echo "layout ergab ${got:-leer}, erwartet $1" >&2
        fail=1
      fi
    }
    layout_is yes \
      2048 1048576 1050624 6291456 7342080 6291456 13633536 8000000 \
      2048 1048576 1050624 6291456 7342080 6291456 13633536 524288
    layout_is yes \
      2048 1048576 1050624 6291456 7342080 6291456 13633536 524288 \
      2048 1048576 1050624 6291456 7342080 6291456 13633536 524288
    layout_is no \
      2048 1048576 1050624 6291456 7342080 6291456 13633537 8000000 \
      2048 1048576 1050624 6291456 7342080 6291456 13633536 524288
    layout_is no \
      2048 1048576 1050624 6291456 7342080 6291456 13633536 100 \
      2048 1048576 1050624 6291456 7342080 6291456 13633536 524288
    layout_is no \
      2048 1048576 1050624 6291456 7342080 6291457 13633536 524288 \
      2048 1048576 1050624 6291456 7342080 6291457 13633536 524288
    if screeno_layout_ok 1 2 3 >/dev/null 2>&1; then
      echo "layout hat zu wenige Werte akzeptiert" >&2
      fail=1
    fi
    mbr=$(mktemp)
    dd if=/dev/zero of="$mbr" bs=512 count=1 >/dev/null 2>&1
    printf '\000\010\000\000' | dd of="$mbr" bs=1 seek=454 conv=notrunc >/dev/null 2>&1
    printf '\000\000\020\000' | dd of="$mbr" bs=1 seek=458 conv=notrunc >/dev/null 2>&1
    part=$(screeno_mbr_part "$mbr" 1) || fail=1
    if [ "$part" != "2048 1048576" ]; then
      echo "MBR-Partition ergab ${part:-leer}, erwartet 2048 1048576" >&2
      fail=1
    fi
    if screeno_mbr_part "$mbr" 5 >/dev/null 2>&1; then
      echo "MBR hat eine fünfte Partition akzeptiert" >&2
      fail=1
    fi
    rm -f "$mbr"
    stamp=$(mktemp)
    dd if=/dev/zero of="$stamp" bs=512 count=2 >/dev/null 2>&1
    printf 'SCREENOVERabcdef123456' | dd of="$stamp" bs=1 seek=512 conv=notrunc >/dev/null 2>&1
    got=$(screeno_image_version "$stamp" || true)
    if [ "$got" != "abcdef123456" ]; then
      echo "Kartenversion ergab ${got:-leer}, erwartet abcdef123456" >&2
      fail=1
    fi
    printf 'ANDEREMARKabcdef123456' | dd of="$stamp" bs=1 seek=512 conv=notrunc >/dev/null 2>&1
    if screeno_image_version "$stamp" >/dev/null 2>&1; then
      echo "falsche Marke lieferte eine Version" >&2
      fail=1
    fi
    rm -f "$stamp"
    [ "$fail" -eq 0 ]
    echo "ok entscheiden"
    exit 0
  fi
  if [ "$#" -ne 8 ]; then
    echo "Aufruf: decide.sh CARD BOOT IDENTITY LAYOUT DATA_OK FITS FOUND SAME" >&2
    exit 2
  fi
  screeno_decide "$@"
fi
