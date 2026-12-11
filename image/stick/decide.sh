#!/bin/sh
# Entscheidet, ob der Stick die SD-Karte beschreibt.
# Eine andere Version auf der Systempartition wird geschrieben.
# Dieselbe Version bleibt. Eine startende Karte ohne Version bleibt.
# Eine Screeno-Datenpartition, die sich nicht lesen lässt, bleibt ebenfalls.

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
  if [ "$found" -eq 1 ] && [ "$same" -eq 0 ]; then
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

# Acht Hex-Zeichen der MBR-Kennung an Offset 440, oder leer wenn sie fehlt.
screeno_disk_id() {
  bytes=$(od -An -tx1 -j440 -N4 "$1" 2>/dev/null || true)
  # shellcheck disable=SC2086
  set -- $bytes
  [ "$#" -eq 4 ] || return 0
  printf '%s%s%s%s\n' "$4" "$3" "$2" "$1" | tr 'ABCDEF' 'abcdef'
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
    expect write 1 0 0 1 1 1 0 0
    expect write 1 1 1 1 1 1 1 0
    expect write 1 0 1 1 1 1 1 0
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
