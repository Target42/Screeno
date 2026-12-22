#!/bin/bash
# Baut die Kartendateien und die Update-Pakete.
#
# Aufruf: build.sh [pi4|pi5 ...]
# Ohne Argument entstehen beide Modelle. Binärdateien und das Basis-Image
# werden einmal gebaut, danach bekommt jedes Modell seinen Gerätbaum.
#
# Läuft auf Linux mit Root, Loop-Geräten und dem Kreuzcompiler für aarch64.
# SCREENO_SERVER ist die Adresse, die der Pi aufruft.
# Der private Schlüssel kommt aus SCREENO_SIGNING_KEY, aus
# SCREENO_SIGNING_KEY_FILE oder aus /etc/screeno/signing.pem.
# SCREENO_DEBUG=1 schaltet SSH ein und legt die Startmeldungen auf HDMI.
# Der öffentliche Schlüssel steht in SCREENO_DEBUG_SSH_KEY oder in der
# Datei SCREENO_DEBUG_SSH_KEY_FILE. Ohne SCREENO_DEBUG bleibt SSH aus.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
# shellcheck disable=SC1091
source "$ROOT/image/layout.env"
# shellcheck disable=SC1091
source "$ROOT/image/base.lock"
# shellcheck disable=SC1091
source "$ROOT/image/board.sh"

if [ "$(id -u)" -ne 0 ]; then
  exec sudo --preserve-env=SCREENO_SERVER,SCREENO_SIGNING_KEY,SCREENO_SIGNING_KEY_FILE,SCREENO_CACHE,SCREENO_DEBUG,SCREENO_DEBUG_SSH_KEY,SCREENO_DEBUG_SSH_KEY_FILE \
    bash "$0" "$@"
fi

# Der Workflow startet dieses Skript mit sudo. Die erzeugten Dateien müssen
# danach dem Runner gehören, sonst kann er das Arbeitsverzeichnis nicht löschen.
CALLER_UID=${SUDO_UID:-}
CALLER_GID=${SUDO_GID:-}

WORK=$ROOT/image/work
OUT=$ROOT/image/out
CACHE=${SCREENO_CACHE:-/var/cache/screeno}
KEY=$WORK/signing.pem
SYS=$WORK/mnt/a
BOOT=$WORK/mnt/boot

mounts=()
loops=()

umount_all() {
  local i
  for ((i=${#mounts[@]}-1; i>=0; i--)); do
    umount "${mounts[i]}" 2>/dev/null || umount -l "${mounts[i]}" 2>/dev/null || true
  done
  mounts=()
}

detach_one() {
  local target=$1 next=() l
  losetup -d "$target" 2>/dev/null || true
  for l in "${loops[@]+"${loops[@]}"}"; do
    [ "$l" = "$target" ] || next+=("$l")
  done
  if [ "${#next[@]}" -eq 0 ]; then
    loops=()
  else
    loops=("${next[@]}")
  fi
}

detach_all() {
  local l
  for l in "${loops[@]+"${loops[@]}"}"; do
    losetup -d "$l" 2>/dev/null || true
  done
  loops=()
}

# Gibt Arbeitsdateien an den Aufrufer zurück. Eingehängte Systempartitionen
# werden nicht angefasst.
give_back() {
  [ -n "$CALLER_UID" ] || return 0
  local path
  for path in "$OUT" "$ROOT/pi/target"; do
    [ -e "$path" ] || continue
    chown -R "$CALLER_UID:$CALLER_GID" "$path" || true
  done
  if [ -e "$WORK" ] && ! findmnt -R -n "$WORK" >/dev/null 2>&1; then
    chown -R "$CALLER_UID:$CALLER_GID" "$WORK" || true
  fi
  return 0
}

cleanup() {
  umount_all
  detach_all
  rm -f "$KEY"
  give_back
}
trap cleanup EXIT

mount_at() {
  local dev=$1 dest=$2 opts=${3:-}
  mkdir -p "$dest"
  if [ -n "$opts" ]; then
    mount -o "$opts" "$dev" "$dest"
  else
    mount "$dev" "$dest"
  fi
  mounts+=("$dest")
}

attach() {
  local img=$1 loop
  loop=$(losetup -Pf --show "$img")
  loops+=("$loop")
  printf '%s\n' "$loop"
}

need_space() {
  local avail
  avail=$(df -B1 --output=avail "$1" | awk 'END {print $1}')
  if [ "$avail" -lt "$2" ]; then
    echo "Zu wenig Platz unter $1: frei $avail, gebraucht $2" >&2
    exit 1
  fi
}

debug_on() {
  case "${SCREENO_DEBUG:-}" in
    1|true|yes) return 0 ;;
  esac
  return 1
}

require_debug_key() {
  DEBUG_PUB=
  debug_on || return 0
  local src line
  if [ -n "${SCREENO_DEBUG_SSH_KEY_FILE:-}" ]; then
    if [ ! -s "$SCREENO_DEBUG_SSH_KEY_FILE" ]; then
      echo "SSH-Schlüssel fehlt: $SCREENO_DEBUG_SSH_KEY_FILE" >&2
      exit 1
    fi
    src=$(tr -d '\r' < "$SCREENO_DEBUG_SSH_KEY_FILE")
  elif [ -n "${SCREENO_DEBUG_SSH_KEY:-}" ]; then
    src=$(printf '%s' "$SCREENO_DEBUG_SSH_KEY" | tr -d '\r')
  else
    echo "SCREENO_DEBUG braucht SCREENO_DEBUG_SSH_KEY oder SCREENO_DEBUG_SSH_KEY_FILE." >&2
    exit 1
  fi
  line=$(printf '%s\n' "$src" | awk 'NF && $1 !~ /^#/ {print; exit}')
  case "$line" in
    ssh-ed25519\ *|ssh-rsa\ *|ecdsa-sha2-*\ *|sk-ssh-ed25519@*\ *|sk-ecdsa-sha2-*@*\ *) ;;
    *)
      echo "SCREENO_DEBUG_SSH_KEY ist kein öffentlicher SSH-Schlüssel." >&2
      exit 1
      ;;
  esac
  DEBUG_PUB=$line
}

require_server() {
  case "${SCREENO_SERVER:-}" in
    http://*|https://*) ;;
    *)
      echo "SCREENO_SERVER fehlt. Die Adresse muss mit http:// oder https:// beginnen." >&2
      exit 1
      ;;
  esac
  case "$SCREENO_SERVER" in
    *[[:space:]]*|*[\'\"]*)
      echo "SCREENO_SERVER enthält ungültige Zeichen." >&2
      exit 1
      ;;
    *127.0.0.1*|*localhost*|*"//[::1]"*)
      echo "SCREENO_SERVER zeigt auf den Build-Rechner. Der Pi braucht die Adresse des Servers im Netz." >&2
      exit 1
      ;;
  esac
}

load_key() {
  mkdir -p "$WORK"
  if [ -n "${SCREENO_SIGNING_KEY_FILE:-}" ]; then
    if [ ! -s "$SCREENO_SIGNING_KEY_FILE" ]; then
      echo "Signaturschlüssel fehlt: $SCREENO_SIGNING_KEY_FILE" >&2
      exit 1
    fi
    cp "$SCREENO_SIGNING_KEY_FILE" "$KEY"
  elif [ -n "${SCREENO_SIGNING_KEY:-}" ]; then
    printf '%s\n' "$SCREENO_SIGNING_KEY" > "$KEY"
  elif [ -s /etc/screeno/signing.pem ]; then
    cp /etc/screeno/signing.pem "$KEY"
  else
    echo "Signaturschlüssel fehlt. Ablegen als Gitea-Secret SCREENO_SIGNING_KEY oder als /etc/screeno/signing.pem." >&2
    echo "Erzeugen: openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:4096 -out signing.pem" >&2
    exit 1
  fi
  tr -d '\r' < "$KEY" > "$KEY.clean"
  mv "$KEY.clean" "$KEY"
  chmod 600 "$KEY"
  openssl pkey -in "$KEY" -noout >/dev/null
}

install_host_tools() {
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  apt-get install -y --no-install-recommends \
    curl ca-certificates xz-utils zstd \
    parted dosfstools e2fsprogs rsync \
    qemu-user-static \
    gcc-aarch64-linux-gnu \
    libc6-dev-arm64-cross \
    openssl fdisk file gawk python3 initramfs-tools-core \
    openssh-client \
    build-essential pkg-config
  if ! command -v rustup >/dev/null 2>&1; then
    curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs \
      | sh -s -- -y --profile minimal --default-toolchain stable
  fi
  if [ -f /root/.cargo/env ]; then
    # shellcheck disable=SC1091
    source /root/.cargo/env
  fi
  export PATH="/root/.cargo/bin:${PATH}"
  # Das Ubuntu-Paket meldet Erfolg, auch wenn keine Toolchain installiert ist.
  if ! rustup show active-toolchain 2>/dev/null | grep -q .; then
    rustup default stable
  fi
  rustup target add aarch64-unknown-linux-gnu
}

build_binaries() {
  echo "Baue Agent und Player für aarch64"
  export CARGO_TARGET_AARCH64_UNKNOWN_LINUX_GNU_LINKER=aarch64-linux-gnu-gcc
  cargo build --manifest-path "$ROOT/pi/Cargo.toml" --release --target aarch64-unknown-linux-gnu -p screeno-agent
  cargo build --manifest-path "$ROOT/pi/Cargo.toml" --release --target aarch64-unknown-linux-gnu -p screeno-player --no-default-features
  local dir=$ROOT/pi/target/aarch64-unknown-linux-gnu/release
  aarch64-linux-gnu-strip "$dir/screeno-agent" "$dir/screeno-player"
  file "$dir/screeno-agent" | grep -q 'ARM aarch64'
  file "$dir/screeno-player" | grep -q 'ARM aarch64'
}

fetch_base() {
  mkdir -p "$CACHE"
  local dest=$CACHE/$BASE_NAME
  if [ ! -f "$dest" ] || ! printf '%s  %s\n' "$BASE_SHA256" "$dest" | sha256sum -c -; then
    echo "Lade $BASE_NAME"
    curl -fL --retry 5 --retry-delay 2 -o "$dest.partial" "$BASE_URL"
    mv "$dest.partial" "$dest"
    printf '%s  %s\n' "$BASE_SHA256" "$dest" | sha256sum -c -
  fi
  echo "Entpacke das Basis-Image"
  xz -d -T0 -c "$dest" > "$WORK/base.img"
  printf '%s  %s\n' "$BASE_IMG_SHA256" "$WORK/base.img" | sha256sum -c -
}

# Plymouth zeigt das Logo, sobald die Grafikausgabe steht. Das Thema liegt im
# Initramfs, damit es vor dem Player da ist. Die Dateien auf der Systempartition
# bleiben für den laufenden Stand.
install_boot_logo() {
  local theme=$SYS/usr/share/plymouth/themes/screeno
  mount --bind "$BOOT" "$SYS/boot/firmware"
  mounts+=("$SYS/boot/firmware")
  mount -t proc proc "$SYS/proc"
  mounts+=("$SYS/proc")
  mount -t sysfs sysfs "$SYS/sys"
  mounts+=("$SYS/sys")
  mount --bind /dev "$SYS/dev"
  mounts+=("$SYS/dev")
  if [ -d /dev/pts ]; then
    mount --bind /dev/pts "$SYS/dev/pts"
    mounts+=("$SYS/dev/pts")
  fi
  if ! chroot "$SYS" sh -c 'command -v plymouth >/dev/null'; then
    rm -f "$SYS/etc/resolv.conf"
    cp /etc/resolv.conf "$SYS/etc/resolv.conf"
    mount --bind /etc/resolv.conf "$SYS/etc/resolv.conf"
    mounts+=("$SYS/etc/resolv.conf")
    chroot "$SYS" apt-get update
    # plymouthd.conf legt erst das Paket an. Eine eigene Datei davor lässt
    # dpkg nach einer Antwort fragen, und der Bau hat keine.
    chroot "$SYS" env DEBIAN_FRONTEND=noninteractive \
      apt-get install -y --no-install-recommends \
      -o Dpkg::Options::=--force-confdef \
      -o Dpkg::Options::=--force-confold \
      plymouth
    umount "$SYS/etc/resolv.conf"
    rm -f "$SYS/etc/resolv.conf"
    ln -sfn /run/NetworkManager/resolv.conf "$SYS/etc/resolv.conf"
    rm -rf "$SYS/var/lib/apt/lists"/*
    local kept=() m
    for m in "${mounts[@]+"${mounts[@]}"}"; do
      [ "$m" = "$SYS/etc/resolv.conf" ] || kept+=("$m")
    done
    mounts=("${kept[@]+"${kept[@]}"}")
  fi
  install -d -m 0755 "$theme" "$SYS/etc/plymouth" "$SYS/etc/initramfs-tools"
  install -m 0644 "$ROOT/image/plymouth/screeno.plymouth" "$theme/screeno.plymouth"
  install -m 0644 "$ROOT/image/plymouth/screeno.script" "$theme/screeno.script"
  install -m 0644 "$ROOT/brand/logo.png" "$theme/logo.png"
  ln -sfn screeno/screeno.plymouth "$SYS/usr/share/plymouth/themes/default.plymouth"
  cat > "$SYS/etc/plymouth/plymouthd.conf" <<'EOF'
[Daemon]
Theme=screeno
ShowDelay=0
DeviceTimeout=30
EOF
  install -d -m 0755 "$SYS/etc/systemd/system/plymouth-quit.service.d"
  install -m 0644 "$ROOT/image/systemd/plymouth-quit-screeno.conf" \
    "$SYS/etc/systemd/system/plymouth-quit.service.d/screeno.conf"
  local mod
  touch "$SYS/etc/initramfs-tools/modules"
  for mod in vc4 v3d; do
    grep -qx "$mod" "$SYS/etc/initramfs-tools/modules" || printf '%s\n' "$mod" >> "$SYS/etc/initramfs-tools/modules"
  done
  chroot "$SYS" update-initramfs -u
  local point next=() m
  for point in "$SYS/dev/pts" "$SYS/dev" "$SYS/sys" "$SYS/proc" "$SYS/boot/firmware"; do
    if findmnt -n "$point" >/dev/null 2>&1; then
      umount "$point" || umount -l "$point" || true
    fi
  done
  for m in "${mounts[@]+"${mounts[@]}"}"; do
    case "$m" in
      "$SYS/dev/pts"|"$SYS/dev"|"$SYS/sys"|"$SYS/proc"|"$SYS/boot/firmware") ;;
      *) next+=("$m") ;;
    esac
  done
  if [ "${#next[@]}" -eq 0 ]; then
    mounts=()
  else
    mounts=("${next[@]}")
  fi
  local initramfs
  initramfs=$(find "$BOOT" -maxdepth 1 -type f -name 'initramfs*' -size +1c -print -quit)
  if [ -z "$initramfs" ]; then
    echo "Initramfs für das Startlogo fehlt." >&2
    exit 1
  fi
}

rewrite_cmdline() {
  local file=$1 line
  line=$(tr -d '\n' < "$file")
  if debug_on; then
    line=${line//console=tty3/console=tty1}
    local word kept=
    for word in $line; do
      case "$word" in
        quiet|splash) ;;
        *) kept="$kept $word" ;;
      esac
    done
    line=${kept# }
  else
    line=${line//console=tty1/console=tty3}
  fi
  # resize gehört zum ersten Start von Raspberry Pi OS. Das Skript setzt eine
  # neue Laufwerkskennung, schreibt cmdline.txt um und zieht Partition 2 bis
  # zum Kartenende. Screeno braucht die feste Kennung und die zweite Systempartition.
  line=$(printf '%s' "$line" | sed -E 's/init=[^ ]+//g; s/(^| )resize( |$)/ /g; s/root=[^ ]+/root=PARTUUID='"$DISK_ID"'-02/')
  local tok
  # cfg80211 sitzt fest im Kernel. Ohne Land bleibt das Funkmodul in der
  # Welt-Regulierung und darf keinen Zugangspunkt öffnen.
  local -a toks=(ro vt.global_cursor_default=0 logo.nologo cfg80211.ieee80211_regdom=DE)
  if debug_on; then
    toks+=(console=tty1)
  else
    toks+=(quiet splash console=tty3 plymouth.ignore-serial-consoles systemd.show_status=false)
  fi
  for tok in "${toks[@]}"; do
    case " $line " in
      *" $tok "*) ;;
      *) line="$line $tok" ;;
    esac
  done
  line=$(printf '%s' "$line" | sed -E 's/ +/ /g; s/^ //; s/ $//')
  printf '%s\n' "$line" > "$file"
}

mask_unit() {
  local name=$1
  ln -sfn /dev/null "$SYS/etc/systemd/system/$name"
  rm -f "$SYS/etc/systemd/system/multi-user.target.wants/$name"
  rm -f "$SYS/etc/systemd/system/timers.target.wants/$name"
  rm -f "$SYS/etc/systemd/system/sockets.target.wants/$name"
  rm -f "$SYS/etc/systemd/system/getty.target.wants/$name"
}

enable_unit() {
  local name=$1
  mkdir -p "$SYS/etc/systemd/system/multi-user.target.wants"
  ln -sfn "/usr/lib/systemd/system/$name" \
    "$SYS/etc/systemd/system/multi-user.target.wants/$name"
}

enable_debug_ssh() {
  local unit
  if [ -z "${DEBUG_PUB:-}" ]; then
    echo "Debug-Schlüssel fehlt." >&2
    exit 1
  fi
  if [ -f "$SYS/usr/lib/systemd/system/ssh.service" ]; then
    unit=/usr/lib/systemd/system/ssh.service
  elif [ -f "$SYS/lib/systemd/system/ssh.service" ]; then
    unit=/lib/systemd/system/ssh.service
  else
    echo "OpenSSH fehlt im Basis-Image." >&2
    exit 1
  fi
  if ! grep -q '^sshd:' "$SYS/etc/passwd"; then
    echo "Benutzer sshd fehlt im Basis-Image." >&2
    exit 1
  fi
  if ! grep -q 'sshd_config\.d/\*\.conf' "$SYS/etc/ssh/sshd_config"; then
    echo "sshd_config bindet sshd_config.d nicht ein." >&2
    exit 1
  fi
  rm -f "$SYS/etc/systemd/system/ssh.service"
  mkdir -p "$SYS/etc/systemd/system/multi-user.target.wants"
  ln -sfn "$unit" "$SYS/etc/systemd/system/multi-user.target.wants/ssh.service"
  sed -i -E \
    's/^[[:space:]]*(PermitRootLogin|PasswordAuthentication|KbdInteractiveAuthentication|ChallengeResponseAuthentication|PubkeyAuthentication)[[:space:]]/# &/' \
    "$SYS/etc/ssh/sshd_config"
  install -d -m 0755 "$SYS/etc/ssh/sshd_config.d"
  cat > "$SYS/etc/ssh/sshd_config.d/screeno-debug.conf" <<'EOF'
PermitRootLogin prohibit-password
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
EOF
  chmod 644 "$SYS/etc/ssh/sshd_config.d/screeno-debug.conf"
  rm -f "$SYS"/etc/ssh/ssh_host_*
  ssh-keygen -q -t ed25519 -N "" -f "$SYS/etc/ssh/ssh_host_ed25519_key"
  ssh-keygen -q -t ecdsa -b 256 -N "" -f "$SYS/etc/ssh/ssh_host_ecdsa_key"
  ssh-keygen -q -t rsa -b 3072 -N "" -f "$SYS/etc/ssh/ssh_host_rsa_key"
  chmod 600 "$SYS"/etc/ssh/ssh_host_*_key
  install -d -m 0700 "$SYS/root/.ssh"
  printf '%s\n' "$DEBUG_PUB" > "$SYS/root/.ssh/authorized_keys"
  chmod 600 "$SYS/root/.ssh/authorized_keys"
  chown -R root:root "$SYS/root/.ssh"
  printf '%s\n' "SSH und HDMI-Konsole sind für die Fehlersuche an." \
    > "$SYS/etc/screeno/debug"
  chmod 644 "$SYS/etc/screeno/debug"
  echo "Debug: SSH mit Schlüssel, Startmeldungen auf HDMI"
}

customize() {
  local sha=$1
  echo "Richte System A ein"
  install -d -m 0755 \
    "$SYS/usr/bin" "$SYS/usr/lib/screeno" "$SYS/usr/share/screeno" \
    "$SYS/etc/screeno" "$SYS/etc/systemd/system" \
    "$SYS/etc/systemd/journald.conf.d" "$SYS/etc/systemd/logind.conf.d" \
    "$SYS/etc/systemd/system.conf.d" "$SYS/var/lib/screeno" \
    "$SYS/var/lib/NetworkManager" "$SYS/var/log" "$SYS/boot/firmware"

  local dir=$ROOT/pi/target/aarch64-unknown-linux-gnu/release
  install -m 0755 "$dir/screeno-agent" "$SYS/usr/bin/screeno-agent"
  install -m 0755 "$dir/screeno-player" "$SYS/usr/bin/screeno-player"
  install -m 0755 "$ROOT/image/data.sh" "$SYS/usr/lib/screeno/data.sh"
  install -m 0644 "$ROOT/image/systemd/screeno-agent.service" \
    "$SYS/usr/lib/systemd/system/screeno-agent.service"
  install -m 0644 "$ROOT/image/systemd/screeno-player.service" \
    "$SYS/usr/lib/systemd/system/screeno-player.service"
  install -m 0644 "$ROOT/image/systemd/screeno-data.service" \
    "$SYS/usr/lib/systemd/system/screeno-data.service"
  install -m 0644 "$ROOT/image/systemd/journald.conf" \
    "$SYS/etc/systemd/journald.conf.d/screeno.conf"
  install -m 0644 "$ROOT/image/systemd/logind.conf" \
    "$SYS/etc/systemd/logind.conf.d/screeno.conf"
  install -m 0644 "$ROOT/image/systemd/watchdog.conf" \
    "$SYS/etc/systemd/system.conf.d/screeno.conf"

  printf 'SCREENO_SERVER=%s\nSCREENO_DATA=/var/lib/screeno\n' "$SCREENO_SERVER" \
    > "$SYS/etc/screeno/environment"
  chmod 644 "$SYS/etc/screeno/environment"
  write_build_env "$SYS/usr/share/screeno/build.env"
  openssl pkey -in "$KEY" -pubout -out "$SYS/usr/share/screeno/update.pub"
  chmod 644 "$SYS/usr/share/screeno/update.pub"

  cat > "$SYS/etc/fstab" <<EOF
/dev/root / ext4 defaults,ro 0 1
PARTUUID=${DISK_ID}-01 /boot/firmware vfat defaults,ro 0 2
PARTUUID=${DISK_ID}-04 /var/lib/screeno ext4 defaults,noatime 0 2
tmpfs /tmp tmpfs defaults,nosuid,nodev,mode=1777 0 0
tmpfs /var/tmp tmpfs defaults,nosuid,nodev,mode=1777 0 0
tmpfs /var/log tmpfs defaults,nosuid,nodev,noatime,mode=0755,size=32m 0 0
tmpfs /var/lib/NetworkManager tmpfs defaults,nosuid,nodev,noatime,mode=0755,size=16m 0 0
tmpfs /var/lib/systemd/timesync tmpfs defaults,nosuid,nodev,noatime,mode=0755,size=1m 0 0
tmpfs /var/lib/systemd/linger tmpfs defaults,nosuid,nodev,noatime,mode=0755,size=1m 0 0
EOF

  mkdir -p "$SYS/var/lib/systemd/timesync" "$SYS/var/lib/systemd/linger"
  # Die Wurzel ist nur lesbar. Swap, cloud-init und die Paketsicherung
  # scheitern dort und füllen sonst den Start mit Fehlern.
  install -d -m 0755 "$SYS/etc/rpi/swap.conf.d" "$SYS/etc/cloud"
  printf '%s\n' '[Main]' 'Mechanism=none' > "$SYS/etc/rpi/swap.conf.d/screeno.conf"
  chmod 644 "$SYS/etc/rpi/swap.conf.d/screeno.conf"
  rm -f "$SYS/var/swap"
  : > "$SYS/etc/cloud/cloud-init.disabled"
  chmod 644 "$SYS/etc/cloud/cloud-init.disabled"
  ln -sfn /usr/share/zoneinfo/Europe/Berlin "$SYS/etc/localtime"
  printf '%s\n' Europe/Berlin > "$SYS/etc/timezone"
  printf '%s\n' screeno > "$SYS/etc/hostname"
  if [ -f "$SYS/etc/hosts" ]; then
    sed -i 's/raspberrypi/screeno/g' "$SYS/etc/hosts"
  fi
  rm -f "$SYS/etc/machine-id"
  : > "$SYS/etc/machine-id"
  rm -f "$SYS"/etc/ssh/ssh_host_*

  if [ -f "$SYS/etc/resolv.conf" ] || [ -L "$SYS/etc/resolv.conf" ]; then
    rm -f "$SYS/etc/resolv.conf"
  fi
  ln -s /run/NetworkManager/resolv.conf "$SYS/etc/resolv.conf"

  find "$SYS/boot/firmware" -mindepth 1 -delete 2>/dev/null || true

  local name
  for name in ssh.service ssh.socket getty@tty1.service \
    serial-getty@ttyAMA0.service serial-getty@ttyS0.service \
    userconfig.service regenerate_ssh_host_keys.service sshswitch.service \
    apt-daily.service apt-daily-upgrade.service apt-daily.timer apt-daily-upgrade.timer \
    man-db.timer logrotate.timer e2scrub_all.timer rpi-resize.service \
    dpkg-db-backup.timer dpkg-db-backup.service \
    cloud-init-main.service cloud-init-local.service cloud-init-network.service \
    cloud-config.service cloud-final.service cloud-init.target; do
    mask_unit "$name"
  done
  enable_unit screeno-agent.service
  enable_unit screeno-player.service
  enable_unit screeno-data.service
  if [ ! -e "$SYS/etc/systemd/system/sysinit.target.wants/systemd-timesyncd.service" ] \
    && [ ! -e "$SYS/usr/lib/systemd/system/sysinit.target.wants/systemd-timesyncd.service" ] \
    && [ -f "$SYS/usr/lib/systemd/system/systemd-timesyncd.service" ]; then
    mkdir -p "$SYS/etc/systemd/system/sysinit.target.wants"
    ln -sfn /usr/lib/systemd/system/systemd-timesyncd.service \
      "$SYS/etc/systemd/system/sysinit.target.wants/systemd-timesyncd.service"
  fi

  install -d -m 0755 "$SYS/etc/NetworkManager/dnsmasq-shared.d"
  if [ -d "$SYS/etc/NetworkManager/system-connections" ] \
    && [ ! -L "$SYS/etc/NetworkManager/system-connections" ]; then
    rm -rf "$SYS/etc/NetworkManager/system-connections"
  fi
  ln -sfn /var/lib/screeno/nm "$SYS/etc/NetworkManager/system-connections"
  install -m 0644 "$ROOT/image/nm/screeno.conf" \
    "$SYS/etc/NetworkManager/dnsmasq-shared.d/screeno.conf"
  install -d -m 0755 "$SYS/etc/NetworkManager/conf.d"
  install -m 0644 "$ROOT/image/nm/wifi-country.conf" \
    "$SYS/etc/NetworkManager/conf.d/wifi-country.conf"

  printf '#!/bin/sh\nexit 101\n' > "$SYS/usr/sbin/policy-rc.d"
  chmod 755 "$SYS/usr/sbin/policy-rc.d"
  local qemu
  local -a pkgs=()
  qemu=$(command -v qemu-aarch64-static)
  install -m 0755 "$qemu" "$SYS/usr/bin/qemu-aarch64-static"
  chroot "$SYS" sh -c 'command -v parted >/dev/null' || pkgs+=(parted)
  chroot "$SYS" sh -c 'command -v iw >/dev/null' || pkgs+=(iw)
  chroot "$SYS" sh -c 'command -v wpa_supplicant >/dev/null' || pkgs+=(wpasupplicant)
  chroot "$SYS" sh -c 'command -v nmcli >/dev/null' || pkgs+=(network-manager)
  chroot "$SYS" sh -c 'command -v ffmpeg >/dev/null' || pkgs+=(ffmpeg)
  if [ "${#pkgs[@]}" -gt 0 ]; then
    # Der Symlink zeigt auf /run/NetworkManager, das es beim Bauen noch nicht gibt.
    rm -f "$SYS/etc/resolv.conf"
    cp /etc/resolv.conf "$SYS/etc/resolv.conf"
    mount --bind /etc/resolv.conf "$SYS/etc/resolv.conf"
    apt_status=0
    chroot "$SYS" apt-get update || apt_status=$?
    if [ "$apt_status" -eq 0 ]; then
      chroot "$SYS" apt-get install -y --no-install-recommends "${pkgs[@]}" || apt_status=$?
    fi
    umount "$SYS/etc/resolv.conf"
    rm -f "$SYS/etc/resolv.conf"
    ln -sfn /run/NetworkManager/resolv.conf "$SYS/etc/resolv.conf"
    rm -rf "$SYS/var/lib/apt/lists"/*
    [ "$apt_status" -eq 0 ]
  fi
  install_boot_logo
  chroot "$SYS" passwd -l root
  awk -F: '$3 >= 1000 && $3 < 65534 {print $1}' "$SYS/etc/passwd" | while read -r user; do
    [ -n "$user" ] || continue
    chroot "$SYS" userdel -r "$user" || chroot "$SYS" userdel "$user"
  done
  rm -f "$SYS/usr/bin/qemu-aarch64-static" "$SYS/usr/sbin/policy-rc.d"
  if debug_on; then
    enable_debug_ssh
  fi
}

# Das Update schreibt nur die Systempartition. Kernel, Initramfs und Kernelzeile
# liegen auf Boot und müssen deshalb im Systemstand mitkommen.
install_boot_payload() {
  local dest=$SYS/usr/lib/screeno/bootfs
  local name
  install -d -m 0755 "$dest"
  for name in cmdline.txt initramfs8 initramfs_2712 kernel8.img kernel_2712.img; do
    if [ -f "$BOOT/$name" ]; then
      install -m 0644 "$BOOT/$name" "$dest/$name"
    fi
  done
  [ -s "$dest/cmdline.txt" ] || {
    echo "Kernelzeile für das Update fehlt." >&2
    exit 1
  }
  [ -s "$dest/initramfs8" ] || [ -s "$dest/initramfs_2712" ] || {
    echo "Initramfs für das Update fehlt." >&2
    exit 1
  }
}

prepare_boot() {
  echo "Schreibe die Bootpartition"
  rewrite_cmdline "$BOOT/cmdline.txt"
  if ! grep -q '^disable_splash=1$' "$BOOT/config.txt"; then
    printf '\ndisable_splash=1\n' >> "$BOOT/config.txt"
  fi
  # Der Regenbogen der Firmware bleibt aus. auto_initramfs lädt das Startlogo.
  if ! grep -Eq '^(auto_initramfs=1|initramfs )' "$BOOT/config.txt"; then
    printf '\nauto_initramfs=1\n' >> "$BOOT/config.txt"
  fi
  cp "$BOOT/config.txt" "$BOOT/tryboot.txt"
  printf 'A\n' > "$BOOT/screeno.slot"
  printf '%s\n' "$sha" > "$BOOT/screeno.version"
  printf '%s\n' "$release" > "$BOOT/screeno.release"
  printf '%s\n' "$built" > "$BOOT/screeno.built"
  rm -f "$BOOT/ssh" "$BOOT/userconf.txt" "$BOOT/userconf"
  # Sektor 1 liegt vor der Bootpartition. Der Stick liest die Version dort,
  # auch wenn die Systempartition sich nicht einhängen lässt.
  case "$sha" in
    [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]) ;;
    *) echo "Version ist nicht zwölf Zeichen: $sha" >&2; exit 1 ;;
  esac
  local tmp
  tmp=$(mktemp)
  dd if=/dev/zero of="$tmp" bs=512 count=1 status=none
  printf 'SCREENOVER%s' "$sha" | dd of="$tmp" bs=1 conv=notrunc status=none
  dd if="$tmp" of="$card_loop" bs=512 seek=1 conv=notrunc status=none
  rm -f "$tmp"
}

stash_dtbs() {
  mkdir -p "$WORK/dtbs"
  find "$BOOT" -maxdepth 1 -name '*.dtb' -exec cp -a {} "$WORK/dtbs/" \;
}

apply_board() {
  local board=$1
  local prefix dtb found
  board_ok "$board"
  prefix=$(board_dtb_prefix "$board")
  dtb=$(board_dtb "$board")
  echo "Lege den Gerätbaum für $(board_label "$board") auf die Karte"
  find "$BOOT" -maxdepth 1 -name '*.dtb' -delete
  found=0
  while IFS= read -r -d '' src; do
    cp -a "$src" "$BOOT/"
    found=1
  done < <(find "$WORK/dtbs" -maxdepth 1 -name "${prefix}*.dtb" -print0)
  if [ "$found" != 1 ] || [ ! -f "$BOOT/$dtb" ]; then
    echo "Basis-Image ohne $dtb" >&2
    exit 1
  fi
  printf '%s\n' "$board" > "$BOOT/screeno.board"
  write_build_env "$SYS/usr/share/screeno/build.env" "$board"
  printf '%s\n' "$board" > "$SYS/usr/share/screeno/board"
}

pack_board() {
  local board=$1
  echo "Packe das Update für $board und prüfe das Image"
  dd if="$IMG" of="$WORK/system-a.img" bs=512 skip="$SYSTEM_A_START" count="$SYSTEM_SECTORS" status=none
  zstd -T0 -16 -f "$WORK/system-a.img" -o "$OUT/screeno-$release-$board-update.img.zst"
  rm -f "$WORK/system-a.img"
  openssl dgst -sha256 -sign "$KEY" -out "$OUT/screeno-$release-$board-update.img.zst.sig" \
    "$OUT/screeno-$release-$board-update.img.zst"
  bash "$ROOT/image/check.sh" "$IMG" "$OUT/screeno-$release-$board-update.img.zst" \
    "$OUT/screeno-$release-$board-update.img.zst.sig"
  xz -T0 -6 -c "$IMG" > "$OUT/screeno-$sha-$board.img.xz"
  openssl dgst -sha256 -sign "$KEY" -out "$OUT/screeno-$sha-$board.img.xz.sig" \
    "$OUT/screeno-$sha-$board.img.xz"
  openssl dgst -sha256 -verify "$OUT/screeno-$sha.pub" \
    -signature "$OUT/screeno-$sha-$board.img.xz.sig" \
    "$OUT/screeno-$sha-$board.img.xz"
}

mount_card() {
  card_loop=$(attach "$IMG")
  mount_at "${card_loop}p1" "$BOOT"
  mount_at "${card_loop}p2" "$SYS"
}

if [ "$#" -eq 0 ]; then
  set -- pi4 pi5
fi
for board in "$@"; do
  board_ok "$board" || exit 1
done

require_server
require_debug_key
if debug_on; then
  echo "Debug-Build: SSH und Startmeldungen auf HDMI"
fi
rm -rf "$WORK" "$OUT"
mkdir -p "$WORK" "$OUT" "$CACHE"
load_key
need_space "$WORK" 17179869184
install_host_tools
build_binaries
fetch_base

echo "Lies das Basis-Image"
base_loop=$(attach "$WORK/base.img")
mount_at "${base_loop}p1" "$WORK/base-boot" ro
mount_at "${base_loop}p2" "$WORK/base-root" ro
if ! findmnt -n -o FSTYPE "$WORK/base-boot" | grep -q vfat; then
  echo "Partition 1 des Basis-Images ist kein FAT." >&2
  exit 1
fi

echo "Lege die Kartendatei an"
IMG=$WORK/screeno.img
truncate -s $((TOTAL_SECTORS * 512)) "$IMG"
sfdisk "$IMG" <<EOF
label: dos
label-id: 0x${DISK_ID}
unit: sectors
sector-size: 512

start=${BOOT_START}, size=${BOOT_SECTORS}, type=c, bootable
start=${SYSTEM_A_START}, size=${SYSTEM_SECTORS}, type=83
start=${SYSTEM_B_START}, size=${SYSTEM_SECTORS}, type=83
start=${DATA_START}, size=${DATA_SECTORS}, type=83
EOF
card_loop=$(attach "$IMG")
mkfs.vfat -F 32 -n boot "${card_loop}p1"
mkfs.ext4 -F -L system-a -m 0 -U 5cee0001-0000-4000-8000-00000000000a "${card_loop}p2"
mkfs.ext4 -F -L system-b -m 0 -U 5cee0001-0000-4000-8000-00000000000b "${card_loop}p3"
mkfs.ext4 -F -L data -m 0 -U 5cee0001-0000-4000-8000-00000000000d "${card_loop}p4"
tune2fs -c 0 -i 0 "${card_loop}p2"
tune2fs -c 0 -i 0 "${card_loop}p3"
tune2fs -c 0 -i 0 "${card_loop}p4"
mount_at "${card_loop}p1" "$BOOT"
mount_at "${card_loop}p2" "$SYS"

echo "Kopiere das System"
rsync -aHXS --numeric-ids "$WORK/base-root/" "$SYS/"
rsync -aH --numeric-ids "$WORK/base-boot/" "$BOOT/"
umount "$WORK/base-boot" "$WORK/base-root"
mounts=("$BOOT" "$SYS")
sync
detach_one "$base_loop"
rm -f "$WORK/base.img"

# Schreibt den Stand, den der Agent meldet. BOARD bleibt leer, bis das Modell festliegt.
write_build_env() {
  local dest=$1
  local board=${2:-}
  {
    printf 'RELEASE=%s\n' "$release"
    printf 'GIT=%s\n' "$sha"
    printf 'BUILT=%s\n' "$built"
    printf 'BASE=%s\n' "$BASE_NAME"
    printf 'SERVER=%s\n' "$SCREENO_SERVER"
    if [ -n "$board" ]; then
      printf 'BOARD=%s\n' "$board"
    fi
    if [ -f "$SYS/etc/screeno/debug" ]; then
      printf 'DEBUG=1\n'
    fi
  } > "$dest"
  chmod 644 "$dest"
}

# image/release ist die Nummer, die Menschen und Geräte sehen. 1.0 oder 1.2.3.
# BUILT ist der Zeitpunkt dieses Commits, damit ein neuer Stand am Datum erkennbar ist.
read_release() {
  local file=$ROOT/image/release raw
  if [ ! -f "$file" ]; then
    echo "Release fehlt: image/release" >&2
    exit 1
  fi
  raw=$(tr -d '[:space:]' < "$file")
  if ! printf '%s\n' "$raw" | grep -Eq '^(0|[1-9][0-9]{0,3})(\.(0|[1-9][0-9]{0,3})){0,2}$'; then
    echo "Release muss eine Nummer wie 1.0 oder 1.2.3 sein, nicht: $raw" >&2
    exit 1
  fi
  printf '%s\n' "$raw"
}

read_built() {
  local raw
  raw=$(git -C "$ROOT" log -1 --format=%cI | tr -d '[:space:]')
  case "$raw" in
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z) ;;
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9][+-][0-9][0-9]:[0-9][0-9]) ;;
    *) echo "Zeitpunkt des Stands fehlt: ${raw:-leer}" >&2; exit 1 ;;
  esac
  printf '%s\n' "$raw"
}

sha=$(git -C "$ROOT" rev-parse --short=12 HEAD)
release=$(read_release)
built=$(read_built)
printf '%s\n%s\n' "$release" "$built" > "$OUT/screeno-$sha.stand"
customize "$sha"
prepare_boot
install_boot_payload
stash_dtbs

sync
umount_all
detach_all
openssl pkey -in "$KEY" -pubout -out "$OUT/screeno-$sha.pub"

for board in "$@"; do
  mount_card
  apply_board "$board"
  sync
  umount_all
  detach_all
  pack_board "$board"
done
rm -f "$IMG"
echo "Fertig: $OUT"
ls -lh "$OUT"
echo "Stick: bash image/stick.sh"
