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

grep -q '^usb_max_current_enable=1$' "$DIR/config.txt" || fail "USB-Start am schwachen Netzteil fehlt"
grep -q '^disable_splash=1$' "$DIR/config.txt" || fail "disable_splash fehlt"
cmdline=$(tr -d '\n' < "$DIR/cmdline.txt")
for tok in modules=loop,squashfs,sd-mod,usb-storage console=tty1 \
  video=HDMI-A-1:1920x1080@60D video=HDMI-A-2:1920x1080@60D; do
  case " $cmdline " in
    *" $tok "*) ;;
    *) fail "cmdline ohne $tok" ;;
  esac
done
case " $cmdline " in
  *" quiet "*) fail "cmdline ist still" ;;
esac
for f in boot/vmlinuz-rpi boot/initramfs-rpi boot/modloop-rpi bcm2712-rpi-5-b.dtb \
  screeno.img.xz screeno.img.xz.sig screeno.pub screeno.img.size \
  screeno/write.sh screeno/decide.sh localhost.apkovl.tar.gz usercfg.txt Liesmich.txt; do
  [ -f "$DIR/$f" ] || fail "$f fehlt"
done
grep -q 'FAT32' "$DIR/Liesmich.txt" || fail "Liesmich nennt kein FAT32"
grep -q 'nicht in einem Ordner' "$DIR/Liesmich.txt" || fail "Liesmich sagt nicht, wohin die Dateien gehören"
echo "ok dateien"

want=$((TOTAL_SECTORS * 512))
got=$(tr -d '[:space:]' < "$DIR/screeno.img.size")
[ "$got" = "$want" ] || fail "Größe $got, erwartet $want"
uncomp=$(xz -l --robot "$DIR/screeno.img.xz" | awk -F '\t' '$1=="totals" { print $5 }')
[ "$uncomp" = "$want" ] || fail "Kartendatei ist $uncomp Byte groß"
openssl dgst -sha256 -verify "$DIR/screeno.pub" \
  -signature "$DIR/screeno.img.xz.sig" "$DIR/screeno.img.xz"
echo "ok signatur"

bash "$DIR/screeno/decide.sh" --test
tar -tzf "$DIR/localhost.apkovl.tar.gz" | grep -q '^etc/local.d/screeno.start$' || fail "Startdienst fehlt"
tar -tzf "$DIR/localhost.apkovl.tar.gz" | grep -q '^etc/runlevels/default/local$' || fail "local ist nicht eingeschaltet"
tar -tzf "$DIR/localhost.apkovl.tar.gz" | grep -q '^usr/bin/openssl$' || fail "openssl fehlt im Alpine"
tar -tzf "$DIR/localhost.apkovl.tar.gz" | grep -q '^usr/bin/xz$' || fail "xz fehlt im Alpine"
tar -tzf "$DIR/localhost.apkovl.tar.gz" | grep -q '^usr/lib/libcrypto.so.3$' || fail "libcrypto fehlt"
tar -tzf "$DIR/localhost.apkovl.tar.gz" | grep -q '^usr/lib/libssl.so.3$' || fail "libssl fehlt"
tar -tzf "$DIR/localhost.apkovl.tar.gz" | grep -q 'usr/lib/liblzma.so.5' || fail "liblzma fehlt"
inittab=$(tar -xOf "$DIR/localhost.apkovl.tar.gz" etc/inittab)
printf '%s\n' "$inittab" | grep -q 'openrc default' || fail "OpenRC startet nicht"
if printf '%s\n' "$inittab" | grep -q getty; then
  fail "Anmeldung am Bildschirm ist eingeschaltet"
fi
tools=$(mktemp -d)
tar -xOf "$DIR/localhost.apkovl.tar.gz" usr/bin/openssl > "$tools/openssl"
tar -xOf "$DIR/localhost.apkovl.tar.gz" usr/bin/xz > "$tools/xz"
file "$tools/openssl" | grep -q 'ARM aarch64' || fail "openssl ist nicht aarch64"
file "$tools/xz" | grep -q 'ARM aarch64' || fail "xz ist nicht aarch64"
rm -rf "$tools"
echo "ok alpine"
echo "Prüfung bestanden"
