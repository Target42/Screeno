#!/bin/bash
# Prüft die Kartendatei ohne Gerät: Partitionen, Dienste, kein Login, Signatur.
set -euo pipefail

if [ "$#" -ne 3 ]; then
  echo "Aufruf: check.sh IMAGE UPDATE SIGNATUR" >&2
  exit 1
fi

ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck disable=SC1091
source "$ROOT/image/layout.env"
# shellcheck disable=SC1091
source "$ROOT/image/board.sh"
# shellcheck disable=SC1091
source "$ROOT/image/stick/decide.sh"
IMG=$1
UPDATE=$2
SIG=$3

if [ "$(id -u)" -ne 0 ]; then
  exec sudo bash "$0" "$@"
fi

export BOOT_START BOOT_SECTORS SYSTEM_A_START SYSTEM_SECTORS SYSTEM_B_START DATA_START DATA_SECTORS DISK_ID
python3 - "$IMG" <<'PY'
import os, subprocess, sys
img = sys.argv[1]
dump = subprocess.check_output(["sfdisk", "-d", img], text=True).lower()
disk = os.environ["DISK_ID"].lower()
if f"label-id: 0x{disk}" not in dump:
    sys.exit("Partitionstabelle hat nicht die Kennung " + disk)
out = subprocess.check_output(["parted", "-m", img, "unit", "s", "print"], text=True)
rows = {}
for line in out.splitlines():
    parts = line.split(":")
    if parts and parts[0].isdigit():
        rows[int(parts[0])] = parts
expected = {
    1: (int(os.environ["BOOT_START"]), int(os.environ["BOOT_SECTORS"])),
    2: (int(os.environ["SYSTEM_A_START"]), int(os.environ["SYSTEM_SECTORS"])),
    3: (int(os.environ["SYSTEM_B_START"]), int(os.environ["SYSTEM_SECTORS"])),
    4: (int(os.environ["DATA_START"]), int(os.environ["DATA_SECTORS"])),
}
for number, (start, size) in expected.items():
    row = rows.get(number)
    if row is None or len(row) < 5:
        sys.exit(f"Partition {number} fehlt")
    got_start = int(row[1].rstrip("s"))
    got_size = int(row[3].rstrip("s"))
    if got_start != start or got_size != size:
        sys.exit(f"Partition {number}: Start {got_start} Größe {got_size}")
if "fat" not in rows[1][4]:
    sys.exit("Partition 1 ist kein FAT")
print("ok partitionen")
PY

actual=$(stat -c %s "$IMG")
want=$((TOTAL_SECTORS * 512))
if [ "$actual" -ne "$want" ]; then
  echo "Imagegröße $actual, erwartet $want" >&2
  exit 1
fi

MNT=$(mktemp -d)
loop=$(losetup -Pf --show "$IMG")
cleanup() {
  umount "$MNT/boot" "$MNT/a" "$MNT/b" "$MNT/data" 2>/dev/null \
    || umount -l "$MNT/boot" "$MNT/a" "$MNT/b" "$MNT/data" 2>/dev/null \
    || true
  losetup -d "$loop" 2>/dev/null || true
  rm -rf "$MNT"
  [ -n "${raw:-}" ] && rm -f "$raw"
  [ -n "${part:-}" ] && rm -f "$part"
  return 0
}
trap cleanup EXIT
mkdir -p "$MNT/boot" "$MNT/a" "$MNT/b" "$MNT/data"
mount -o ro "${loop}p1" "$MNT/boot"
mount -o ro "${loop}p2" "$MNT/a"
mount -o ro "${loop}p3" "$MNT/b"
mount -o ro "${loop}p4" "$MNT/data"

fail() {
  echo "Prüfung: $*" >&2
  exit 1
}

# Listet den Inhalt des Initramfs. lsinitramfs liegt auf dem Bau-Rechner oft nicht.
initramfs_has() {
  local img=$1 path=$2
  if command -v lsinitramfs >/dev/null; then
    lsinitramfs "$img" | grep -q "$path"
    return
  fi
  python3 - "$img" "$path" <<'PY'
import bz2, gzip, io, lzma, subprocess, sys

img, needle = sys.argv[1], sys.argv[2].encode()
data = open(img, "rb").read()
magics = (
    (b"\x1f\x8b", "gzip"),
    (b"\xfd7zXZ\x00", "xz"),
    (b"BZh", "bzip2"),
    (b"\x28\xb5\x2f\xfd", "zstd"),
    (b"\x04\x22\x4d\x18", "lz4"),
)

def align4(n):
    return (n + 3) & ~3

def kind_at(buf, pos):
    for magic, kind in magics:
        if buf.startswith(magic, pos):
            return kind
    return None

def skip_cpio(buf, pos):
    while True:
        if pos + 110 > len(buf) or buf[pos:pos + 6] not in (b"070701", b"070702"):
            raise SystemExit("Initramfs-Cpio ist ungültig")
        filesize = int(buf[pos + 54:pos + 62], 16)
        namesize = int(buf[pos + 94:pos + 102], 16)
        pos += 110
        name = buf[pos:pos + namesize]
        pos = align4(pos + namesize)
        pos = align4(pos + filesize)
        if name.startswith(b"TRAILER!!!"):
            return pos

def read_one(kind, blob):
    bio = io.BytesIO(blob)
    if kind == "gzip":
        with gzip.GzipFile(fileobj=bio) as src:
            plain = src.read()
        return plain, bio.tell()
    if kind == "xz":
        with lzma.LZMAFile(bio) as src:
            plain = src.read()
        return plain, bio.tell()
    if kind == "bzip2":
        with bz2.BZ2File(bio) as src:
            plain = src.read()
        return plain, bio.tell()
    tool = ["zstd", "-d", "-c"] if kind == "zstd" else ["lz4", "-d", "-c"]
    proc = subprocess.run(tool, input=blob, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    if proc.returncode != 0:
        raise SystemExit("Initramfs lässt sich nicht entpacken (" + kind + ")")
    return proc.stdout, len(blob)

plain = bytearray()
pos = 0
while pos < len(data):
    while pos < len(data) and data[pos] == 0:
        pos += 1
    if pos >= len(data):
        break
    if data.startswith((b"070701", b"070702"), pos):
        end = skip_cpio(data, pos)
        plain += data[pos:end]
        pos = end
        continue
    kind = kind_at(data, pos)
    if kind is None:
        raise SystemExit("Initramfs-Format unbekannt")
    chunk, used = read_one(kind, data[pos:])
    if used <= 0:
        raise SystemExit("Initramfs lässt sich nicht entpacken")
    plain += chunk
    pos += used
sys.exit(0 if needle in plain else 1)
PY
}

A=$MNT/a
cmdline=$(tr -d '\n' < "$MNT/boot/cmdline.txt")
toks=(
  "root=PARTUUID=${DISK_ID}-02"
  ro
  vt.global_cursor_default=0
  logo.nologo
  cfg80211.ieee80211_regdom=DE
)
if [ -f "$A/etc/screeno/debug" ]; then
  toks+=(console=tty1)
else
  toks+=(quiet splash console=tty3 plymouth.ignore-serial-consoles systemd.show_status=false)
fi
for tok in "${toks[@]}"; do
  case " $cmdline " in
    *" $tok "*) ;;
    *) fail "cmdline ohne $tok" ;;
  esac
done
if [ -f "$A/etc/screeno/debug" ]; then
  case " $cmdline " in
    *" quiet "*) fail "Debug-Image unterdrückt die Startmeldungen" ;;
    *" splash "*) fail "Debug-Image zeigt das Startlogo" ;;
    *" console=tty3 "*) fail "Debug-Konsole liegt nicht auf HDMI" ;;
  esac
fi
case "$cmdline" in
  *init=*) fail "cmdline startet noch init_resize" ;;
  *video=HDMI-A-*) fail "cmdline erzwingt eine Auflösung" ;;
esac
case " $cmdline " in
  *" resize "*) fail "cmdline startet noch die Partitionsvergrößerung" ;;
esac
[ "$(tr -d '[:space:]' < "$MNT/boot/screeno.slot")" = A ] || fail "Slot ist nicht A"
[ -s "$MNT/boot/screeno.version" ] || fail "Version auf der Bootpartition fehlt"
bootver=$(tr -d '[:space:]' < "$MNT/boot/screeno.version")
stamp=$(screeno_image_version "$IMG" || true)
[ "$stamp" = "$bootver" ] || fail "Version auf der Bootpartition weicht ab"
gitver=$(awk -F= '$1=="GIT" { gsub(/[[:space:]]/, "", $2); print $2; exit }' \
  "$A/usr/share/screeno/build.env")
[ "$stamp" = "$gitver" ] || fail "Version im System weicht ab"
[ ! -e "$MNT/boot/ssh" ] || fail "SSH ist über die Bootpartition eingeschaltet"
[ ! -e "$MNT/boot/userconf.txt" ] || fail "userconf liegt noch auf der Bootpartition"
grep -q '^disable_splash=1$' "$MNT/boot/config.txt" || fail "disable_splash fehlt"
grep -Eq '^(auto_initramfs=1|initramfs )' "$MNT/boot/config.txt" || fail "Initramfs wird nicht geladen"
initramfs=$(find "$MNT/boot" -maxdepth 1 -type f -name 'initramfs*' -size +1c -print -quit)
[ -n "$initramfs" ] || fail "Initramfs fehlt"
[ -x "$A/usr/bin/plymouth" ] || fail "Plymouth fehlt"
[ -f "$A/usr/share/plymouth/themes/screeno/screeno.script" ] || fail "Startlogo fehlt"
[ -s "$A/usr/share/plymouth/themes/screeno/logo.png" ] || fail "Logobild fehlt"
grep -q '^Theme=screeno$' "$A/etc/plymouth/plymouthd.conf" || fail "Plymouth-Thema fehlt"
grep -q 'retain-splash' "$A/etc/systemd/system/plymouth-quit.service.d/screeno.conf" \
  || fail "Plymouth gibt das Startlogo zu früh frei"
initramfs_has "$initramfs" 'plymouth/themes/screeno/screeno.script' \
  || fail "Startlogo fehlt im Initramfs"
initramfs_has "$initramfs" 'plymouth/themes/screeno/logo.png' \
  || fail "Logobild fehlt im Initramfs"
[ -s "$A/usr/lib/screeno/bootfs/cmdline.txt" ] || fail "Kernelzeile für das Update fehlt"
[ -s "$A/usr/lib/screeno/bootfs/initramfs8" ] || [ -s "$A/usr/lib/screeno/bootfs/initramfs_2712" ] \
  || fail "Initramfs für das Update fehlt"
grep -q 'splash' "$A/usr/lib/screeno/bootfs/cmdline.txt" \
  || [ -f "$A/etc/screeno/debug" ] \
  || fail "Update-Kernelzeile ohne splash"
[ -s "$MNT/boot/screeno.board" ] || fail "Modell fehlt"
board=$(tr -d '[:space:]' < "$MNT/boot/screeno.board")
board_ok "$board" || fail "Modell $board"
want=$(board_dtb "$board")
prefix=$(board_dtb_prefix "$board")
[ -f "$MNT/boot/$want" ] || fail "Gerätbaum $want fehlt"
if [ -n "$(find "$MNT/boot" -maxdepth 1 -name '*.dtb' ! -name "${prefix}*.dtb" -print -quit)" ]; then
  fail "Gerätbaum eines anderen Modells liegt im Image"
fi
[ -s "$A/usr/share/screeno/board" ] || fail "Modell im System fehlt"
[ "$(tr -d '[:space:]' < "$A/usr/share/screeno/board")" = "$board" ] || fail "System nennt ein anderes Modell"
grep -q "^BOARD=${board}$" "$A/usr/share/screeno/build.env" || fail "BOARD fehlt"
grep -E '^RELEASE=(0|[1-9][0-9]{0,3})(\.(0|[1-9][0-9]{0,3})){0,2}$' \
  "$A/usr/share/screeno/build.env" || fail "Release fehlt"
grep -E '^BUILT=[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(Z|[+-][0-9]{2}:[0-9]{2})$' \
  "$A/usr/share/screeno/build.env" || fail "Zeitpunkt fehlt"
[ -s "$MNT/boot/screeno.release" ] || fail "Release auf der Bootpartition fehlt"
[ -s "$MNT/boot/screeno.built" ] || fail "Zeitpunkt auf der Bootpartition fehlt"
bootrel=$(tr -d '[:space:]' < "$MNT/boot/screeno.release")
bootbuilt=$(tr -d '[:space:]' < "$MNT/boot/screeno.built")
grep -q "^RELEASE=${bootrel}$" "$A/usr/share/screeno/build.env" || fail "Release weicht ab"
grep -q "^BUILT=${bootbuilt}$" "$A/usr/share/screeno/build.env" || fail "Zeitpunkt weicht ab"
echo "ok boot"

file "$A/usr/bin/screeno-agent" | grep -q 'ARM aarch64' || fail "Agent ist nicht aarch64"
file "$A/usr/bin/screeno-player" | grep -q 'ARM aarch64' || fail "Player ist nicht aarch64"
[ -x "$A/usr/lib/screeno/data.sh" ] || fail "data.sh fehlt"
grep -q 'Laufwerkskennung wiederhergestellt' "$A/usr/lib/screeno/data.sh" \
  || fail "data.sh hält die Laufwerkskennung nicht fest"
[ -x "$A/usr/sbin/parted" ] || fail "parted fehlt"
if [ ! -x "$A/usr/bin/partx" ] && [ ! -x "$A/usr/sbin/partx" ] && [ ! -x "$A/sbin/partx" ]; then
  fail "partx fehlt"
fi
[ "$(readlink "$A/etc/NetworkManager/system-connections")" = /var/lib/screeno/nm ] \
  || fail "WLAN-Verbindungen liegen nicht auf der Datenpartition"
grep -q '^address=/#/10.42.0.1$' "$A/etc/NetworkManager/dnsmasq-shared.d/screeno.conf" \
  || fail "Einrichtungsseite bekommt keine Namensauflösung"
grep -q '^wifi.country=DE$' "$A/etc/NetworkManager/conf.d/wifi-country.conf" \
  || fail "WLAN-Land ist nicht DE"
[ -x "$A/usr/bin/nmcli" ] || fail "NetworkManager fehlt"
if [ ! -x "$A/usr/sbin/iw" ] && [ ! -x "$A/usr/bin/iw" ]; then
  fail "iw fehlt"
fi
if [ ! -x "$A/usr/sbin/wpa_supplicant" ] && [ ! -x "$A/sbin/wpa_supplicant" ]; then
  fail "wpa_supplicant fehlt"
fi
grep -q '^SCREENO_SERVER=http' "$A/etc/screeno/environment" || fail "Serveradresse fehlt"
grep -q '^SCREENO_DATA=/var/lib/screeno$' "$A/etc/screeno/environment" || fail "Datenpfad fehlt"
if grep -q -E '127\.0\.0\.1|localhost' "$A/etc/screeno/environment"; then
  fail "Serveradresse zeigt auf localhost"
fi
grep -q '^/dev/root / ext4 defaults,ro' "$A/etc/fstab" || fail "Wurzel ist nicht nur lesbar"
grep -q "PARTUUID=${DISK_ID}-04 /var/lib/screeno" "$A/etc/fstab" || fail "Datenpartition fehlt in fstab"
grep -q "PARTUUID=${DISK_ID}-01 /boot/firmware vfat defaults,ro" "$A/etc/fstab" || fail "Boot ist beschreibbar"
grep -q '^tmpfs /var/lib/systemd/timesync tmpfs ' "$A/etc/fstab" || fail "Uhr kann ihren Stand nicht speichern"
grep -q '^tmpfs /var/lib/systemd/linger tmpfs ' "$A/etc/fstab" || fail "logind kann seinen Stand nicht ablegen"
[ -f "$A/etc/cloud/cloud-init.disabled" ] || fail "cloud-init ist nicht abgeschaltet"
grep -q '^Mechanism=none$' "$A/etc/rpi/swap.conf.d/screeno.conf" || fail "Swap ist nicht abgeschaltet"
[ ! -e "$A/var/swap" ] || fail "Swapdatei liegt noch im Image"
readlink "$A/etc/localtime" | grep -q 'Europe/Berlin' || fail "Zeitzone ist nicht Berlin"
[ -f "$A/usr/share/screeno/update.pub" ] || fail "öffentlicher Schlüssel fehlt"
[ -L "$A/etc/systemd/system/multi-user.target.wants/screeno-agent.service" ] || fail "Agent ist nicht eingeschaltet"
[ -L "$A/etc/systemd/system/multi-user.target.wants/screeno-player.service" ] || fail "Player ist nicht eingeschaltet"
[ -L "$A/etc/systemd/system/multi-user.target.wants/screeno-data.service" ] || fail "Datendienst ist nicht eingeschaltet"
if [ -f "$A/etc/screeno/debug" ]; then
  [ -L "$A/etc/systemd/system/multi-user.target.wants/ssh.service" ] \
    || fail "SSH ist nicht eingeschaltet"
  [ "$(readlink "$A/etc/systemd/system/multi-user.target.wants/ssh.service")" != /dev/null ] \
    || fail "SSH ist nicht eingeschaltet"
  if [ -L "$A/etc/systemd/system/ssh.service" ]; then
    [ "$(readlink "$A/etc/systemd/system/ssh.service")" != /dev/null ] || fail "SSH ist maskiert"
  fi
  [ "$(readlink "$A/etc/systemd/system/ssh.socket")" = /dev/null ] || fail "SSH-Socket ist nicht maskiert"
  [ -s "$A/etc/ssh/ssh_host_ed25519_key" ] || fail "SSH-Hostschlüssel fehlt"
  [ -s "$A/root/.ssh/authorized_keys" ] || fail "SSH-Anmeldeschlüssel fehlt"
  grep -q '^PermitRootLogin prohibit-password$' "$A/etc/ssh/sshd_config.d/screeno-debug.conf" \
    || fail "SSH erlaubt kein Schlüssel-Login"
  grep -q '^PasswordAuthentication no$' "$A/etc/ssh/sshd_config.d/screeno-debug.conf" \
    || fail "SSH erlaubt ein Passwort"
else
  [ "$(readlink "$A/etc/systemd/system/ssh.service")" = /dev/null ] || fail "SSH ist nicht maskiert"
  [ "$(readlink "$A/etc/systemd/system/ssh.socket")" = /dev/null ] || fail "SSH-Socket ist nicht maskiert"
  [ ! -s "$A/root/.ssh/authorized_keys" ] || fail "SSH-Anmeldeschlüssel liegt im Image"
  if find "$A/etc/ssh" -name 'ssh_host_*_key' -print -quit 2>/dev/null | grep -q .; then
    fail "SSH-Hostschlüssel liegen im Image"
  fi
fi
[ "$(readlink "$A/etc/systemd/system/getty@tty1.service")" = /dev/null ] || fail "Anmeldung am Bildschirm ist nicht maskiert"
if [ -f "$A/usr/lib/systemd/system/rpi-resize.service" ] || [ -f "$A/lib/systemd/system/rpi-resize.service" ]; then
  [ "$(readlink "$A/etc/systemd/system/rpi-resize.service")" = /dev/null ] || fail "Partitionsvergrößerung ist nicht maskiert"
fi
[ "$(readlink "$A/etc/systemd/system/dpkg-db-backup.timer")" = /dev/null ] || fail "Paketsicherung ist nicht maskiert"
[ "$(readlink "$A/etc/systemd/system/cloud-init-main.service")" = /dev/null ] || fail "cloud-init ist nicht maskiert"
sync=$(find "$A/etc/systemd" "$A/usr/lib/systemd" \
  -path '*.wants/systemd-timesyncd.service' -print -quit 2>/dev/null || true)
if [ -z "$sync" ] || [ "$(readlink "$sync")" = /dev/null ]; then
  fail "Zeitsynchronisation ist aus"
fi
rootpw=$(awk -F: '$1=="root" {print $2}' "$A/etc/shadow")
case "$rootpw" in
  '!'*|"*"*) ;;
  *) fail "Root ist nicht gesperrt" ;;
esac
if awk -F: '$3 >= 1000 && $3 < 65534 {found=1} END {exit !found}' "$A/etc/passwd"; then
  fail "Es gibt noch ein Benutzerkonto"
fi
echo "ok system"

if find "$MNT/b" -mindepth 1 ! -path "$MNT/b/lost+found" ! -path "$MNT/b/lost+found/*" | grep -q .; then
  fail "System B ist nicht leer"
fi
if find "$MNT/data" -mindepth 1 ! -path "$MNT/data/lost+found" ! -path "$MNT/data/lost+found/*" | grep -q .; then
  fail "Datenpartition ist nicht leer"
fi
echo "ok leer"

openssl dgst -sha256 -verify "$A/usr/share/screeno/update.pub" -signature "$SIG" "$UPDATE"
raw=$(mktemp)
part=$(mktemp)
zstd -d -c "$UPDATE" > "$raw"
dd if="$IMG" of="$part" bs=512 skip="$SYSTEM_A_START" count="$SYSTEM_SECTORS" status=none
cmp -s "$raw" "$part" || fail "Update-Paket ist nicht System A"
echo "ok signatur"
echo "Prüfung bestanden"
