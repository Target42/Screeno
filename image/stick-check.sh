#!/bin/bash
# Prüft die Dateien für den USB-Stick ohne Gerät.
set -euo pipefail

if [ "$#" -gt 1 ]; then
  echo "Aufruf: stick-check.sh [VERZEICHNIS]" >&2
  exit 1
fi

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck disable=SC1091
source "$ROOT/image/layout.env"
# shellcheck disable=SC1091
source "$ROOT/image/board.sh"
bash "$ROOT/image/stick/decide.sh" --test

if [ "$#" -eq 0 ]; then
  exit 0
fi

DIR=$1
if [ ! -d "$DIR" ]; then
  echo "Kein Verzeichnis: $DIR" >&2
  exit 1
fi

fail() {
  echo "Prüfung: $*" >&2
  exit 1
}

grep -q '^disable_splash=1$' "$DIR/config.txt" || fail "disable_splash fehlt"
[ -s "$DIR/screeno.board" ] || fail "Modell fehlt"
board=$(tr -d '[:space:]' < "$DIR/screeno.board")
board_ok "$board" || fail "Modell $board"
want=$(board_dtb "$board")
prefix=$(board_dtb_prefix "$board")
[ -f "$DIR/$want" ] || fail "Gerätbaum $want fehlt"
base_apk=
for f in "$DIR"/apks/aarch64/alpine-base-*.apk; do
  [ -f "$f" ] || continue
  base_apk=$f
done
[ -n "$base_apk" ] || fail "alpine-base fehlt"
if [ -n "$(find "$DIR" -maxdepth 1 -name '*.dtb' ! -name "${prefix}*.dtb" -print -quit)" ]; then
  fail "Gerätbaum eines anderen Modells liegt auf dem Stick"
fi
label=$(board_label "$board")
grep -q "Dieses Image ist für den ${label}." "$DIR/Liesmich.txt" || fail "Liesmich nennt das Modell nicht"
if [ "$board" = pi5 ]; then
  grep -q '^usb_max_current_enable=1$' "$DIR/config.txt" || fail "USB-Start am schwachen Netzteil fehlt"
  grep -q '^usb_max_current_enable=1$' "$DIR/usercfg.txt" || fail "USB-Start fehlt in usercfg"
else
  if grep -q '^usb_max_current_enable=' "$DIR/config.txt" \
    || grep -q '^usb_max_current_enable=' "$DIR/usercfg.txt"; then
    fail "Pi 4 setzt die Stromgrenze des Pi 5"
  fi
fi
if grep -q '^dtoverlay=vc4-kms' "$DIR/usercfg.txt" \
  || grep -q '^disable_fw_kms_setup=' "$DIR/usercfg.txt"; then
  fail "HDMI-Treiber übernimmt den Bildschirm, bevor er geladen ist"
fi
cmdline=$(tr -d '\n' < "$DIR/cmdline.txt")
for tok in modules=loop,squashfs,sd-mod,usb-storage console=tty1 consoleblank=0; do
  case " $cmdline " in
    *" $tok "*) ;;
    *) fail "cmdline ohne $tok" ;;
  esac
done
case " $cmdline " in
  *" quiet "*) fail "cmdline ist still" ;;
  *" video="*) fail "cmdline erzwingt eine Auflösung" ;;
  *" init=/sbin/screeno-init "*) ;;
  *) fail "cmdline startet nicht screeno-init" ;;
esac
for f in boot/vmlinuz-rpi boot/initramfs-rpi boot/modloop-rpi \
  apks/.boot_repository \
  screeno.img.xz screeno.img.xz.sig screeno.pub screeno.img.size screeno.version screeno.release \
  screeno.built screeno.board \
  screeno/write.sh screeno/decide.sh localhost.apkovl.tar.gz usercfg.txt Liesmich.txt; do
  [ -f "$DIR/$f" ] || fail "$f fehlt"
done
grep -q 'FAT32' "$DIR/Liesmich.txt" || fail "Liesmich nennt kein FAT32"
grep -q 'nicht in einem Ordner' "$DIR/Liesmich.txt" || fail "Liesmich sagt nicht, wohin die Dateien gehören"
grep -q 'ohne SD-Karte' "$DIR/Liesmich.txt" || fail "Liesmich sagt nicht, ohne Karte zu starten"
grep -q 'Karte einzulegen' "$DIR/Liesmich.txt" || fail "Liesmich fordert nicht zum Einlegen auf"
grep -q 'Bitte eine SD-Karte einlegen.' "$DIR/screeno/write.sh" || fail "Aufforderung auf dem Bildschirm fehlt"
if grep -q '> /dev/console' "$DIR/screeno/write.sh" \
  || grep -q '> /dev/tty1' "$DIR/screeno/write.sh"; then
  fail "Meldungen gehen an mehrere Geräte und erscheinen doppelt"
fi
grep -q 'Kopplung und Daten bleiben.' "$DIR/screeno/write.sh" || fail "Versionswechsel löscht die Kopplung"
grep -q 'laufende System zum Stick passen' "$DIR/screeno/write.sh" \
  || fail "Stick hält einen halben Schreibvorgang für fertig"
grep -q 'iflag=fullblock' "$DIR/screeno/write.sh" \
  || fail "Keep-Schreiben zählt kurze Pipe-Reads als volle Blöcke"
grep -q 'iflag=fullblock' "$DIR/screeno/decide.sh" \
  || fail "Versionslesen zählt kurze Pipe-Reads als volle Blöcke"
echo "ok dateien"

ver=$(tr -d '[:space:]' < "$DIR/screeno.version")
[ "${#ver}" -eq 12 ] || fail "Version ist nicht zwölf Zeichen"
case "$ver" in
  *[!0-9a-f]*) fail "Version ist keine Kennung" ;;
esac
# shellcheck disable=SC1091
. "$ROOT/image/stick/decide.sh"
stamp=$(screeno_xz_version "$DIR/screeno.img.xz" || true)
[ "$stamp" = "$ver" ] || fail "Version im Abbild weicht ab"
rel=$(tr -d '[:space:]' < "$DIR/screeno.release")
built=$(tr -d '[:space:]' < "$DIR/screeno.built")
printf '%s\n' "$rel" | grep -Eq '^(0|[1-9][0-9]{0,3})(\.(0|[1-9][0-9]{0,3})){0,2}$' \
  || fail "Release fehlt"
printf '%s\n' "$built" | grep -Eq '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(Z|[+-][0-9]{2}:[0-9]{2})$' \
  || fail "Zeitpunkt fehlt"
want=$((TOTAL_SECTORS * 512))
got=$(tr -d '[:space:]' < "$DIR/screeno.img.size")
[ "$got" = "$want" ] || fail "Größe $got, erwartet $want"
uncomp=$(xz -l --robot "$DIR/screeno.img.xz" | awk -F '\t' '$1=="totals" { print $5 }')
[ "$uncomp" = "$want" ] || fail "Kartendatei ist $uncomp Byte groß"
openssl dgst -sha256 -verify "$DIR/screeno.pub" \
  -signature "$DIR/screeno.img.xz.sig" "$DIR/screeno.img.xz"
echo "ok signatur"

bash "$DIR/screeno/decide.sh" --test
# grep -q schließt die Pipe sofort. Mit pipefail gilt tar dann als Fehler,
# obwohl der Eintrag im Archiv steht.
members=$(tar -tzf "$DIR/localhost.apkovl.tar.gz" | sed 's|^\./||')
need() {
  grep -Fxq "$1" <<< "$members" || fail "$2"
}
need "bin/busybox" "busybox fehlt im Alpine"
need "bin/sh" "shell fehlt im Alpine"
need "lib/ld-musl-aarch64.so.1" "musl fehlt im Alpine"
need "sbin/openrc" "openrc fehlt im Alpine"
need "sbin/getty" "getty fehlt im Alpine"
need "usr/bin/md5sum" "md5sum fehlt im Alpine"
grep -Eq '^run/?$' <<< "$members" || fail "run fehlt"
need "sbin/screeno-init" "screeno-init fehlt"
need "etc/.default_boot_services" "Startdienste fehlen"
need "etc/local.d/screeno.start" "Startdienst fehlt"
need "etc/runlevels/default/local" "local ist nicht eingeschaltet"
need "usr/bin/openssl" "openssl fehlt im Alpine"
need "usr/bin/xz" "xz fehlt im Alpine"
need "usr/lib/libcrypto.so.3" "libcrypto fehlt"
need "usr/lib/libssl.so.3" "libssl fehlt"
grep -Fq 'usr/lib/liblzma.so.5' <<< "$members" || fail "liblzma fehlt"
init_line=$(tar -tvzf "$DIR/localhost.apkovl.tar.gz" sbin/screeno-init)
case "$init_line" in
  -rwx*) ;;
  *) fail "screeno-init ist nicht ausführbar" ;;
esac
init_body=$(tar -xOf "$DIR/localhost.apkovl.tar.gz" sbin/screeno-init)
grep -q 'exec /bin/busybox init' <<< "$init_body" || fail "screeno-init startet BusyBox nicht"
start_body=$(tar -xOf "$DIR/localhost.apkovl.tar.gz" etc/local.d/screeno.start)
if grep -q '> /dev/console' <<< "$start_body" || grep -q '> /dev/tty1' <<< "$start_body"; then
  fail "Startmeldung geht an mehrere Geräte und erscheint doppelt"
fi
inittab=$(tar -xOf "$DIR/localhost.apkovl.tar.gz" etc/inittab)
grep -q 'openrc default' <<< "$inittab" || fail "OpenRC startet nicht"
if grep -q getty <<< "$inittab"; then
  fail "Anmeldung am Bildschirm ist eingeschaltet"
fi
tools=$(mktemp -d)
tar -xOf "$DIR/localhost.apkovl.tar.gz" usr/bin/openssl > "$tools/openssl"
tar -xOf "$DIR/localhost.apkovl.tar.gz" usr/bin/xz > "$tools/xz"
tar -xOf "$DIR/localhost.apkovl.tar.gz" bin/busybox > "$tools/busybox"
openssl_kind=$(file "$tools/openssl")
xz_kind=$(file "$tools/xz")
busybox_kind=$(file "$tools/busybox")
grep -q 'ARM aarch64' <<< "$openssl_kind" || fail "openssl ist nicht aarch64"
grep -q 'ARM aarch64' <<< "$xz_kind" || fail "xz ist nicht aarch64"
grep -q 'ARM aarch64' <<< "$busybox_kind" || fail "busybox ist nicht aarch64"
busybox_line=$(tar -tvzf "$DIR/localhost.apkovl.tar.gz" bin/busybox)
case "$busybox_line" in
  -rwx*) ;;
  *) fail "busybox ist nicht ausführbar" ;;
esac
rm -rf "$tools"
echo "ok alpine"
echo "Prüfung bestanden"
