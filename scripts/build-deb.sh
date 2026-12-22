#!/bin/bash
# Baut das Debian-Paket für den Screeno-Server.
#
# Aufruf: build-deb.sh [amd64|arm64]
# Ohne Argument gilt die Architektur dieses Rechners.
# Das Paket liegt danach unter dist/.

set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

if [ "$(uname -s)" != Linux ]; then
  echo "Das Paket wird auf Linux gebaut." >&2
  exit 1
fi

ARCH=${1:-}
if [ -z "$ARCH" ]; then
  case "$(uname -m)" in
    x86_64) ARCH=amd64 ;;
    aarch64|arm64) ARCH=arm64 ;;
    *)
      echo "Architektur muss amd64 oder arm64 sein." >&2
      exit 1
      ;;
  esac
fi
case "$ARCH" in
  amd64) GOARCH=amd64 ;;
  arm64) GOARCH=arm64 ;;
  *)
    echo "Architektur muss amd64 oder arm64 sein: $ARCH" >&2
    exit 1
    ;;
esac

VERSION=$(tr -d '[:space:]' < "$ROOT/image/release")
if [ -z "$VERSION" ]; then
  echo "Die Version in image/release fehlt." >&2
  exit 1
fi

if ! command -v go >/dev/null; then
  echo "Go fehlt. Der Server braucht Go 1.26." >&2
  exit 1
fi
if ! command -v dpkg-deb >/dev/null; then
  echo "dpkg-deb fehlt." >&2
  exit 1
fi

STAGE=$(mktemp -d)
trap 'rm -rf "$STAGE"' EXIT

echo "Baue screeno für linux/$GOARCH"
(
  cd "$ROOT/server"
  CGO_ENABLED=0 GOOS=linux GOARCH=$GOARCH go build -trimpath -ldflags="-s -w" -o "$STAGE/screeno" ./cmd/screeno
)

PKG=$STAGE/pkg
install -d -m 0755 \
  "$PKG/DEBIAN" \
  "$PKG/usr/bin" \
  "$PKG/usr/lib/systemd/system" \
  "$PKG/etc/screeno" \
  "$PKG/usr/share/doc/screeno-server"

install -m 0755 "$STAGE/screeno" "$PKG/usr/bin/screeno"
install -m 0644 "$ROOT/deploy/screeno.service" "$PKG/usr/lib/systemd/system/screeno.service"
install -m 0640 "$ROOT/deploy/server.env" "$PKG/etc/screeno/server.env"
install -m 0644 "$ROOT/README.md" "$PKG/usr/share/doc/screeno-server/README.md"
install -m 0644 "$ROOT/LICENSE" "$PKG/usr/share/doc/screeno-server/copyright"

sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$ARCH/" \
  "$ROOT/deploy/debian/control" > "$PKG/DEBIAN/control"
install -m 0644 "$ROOT/deploy/debian/conffiles" "$PKG/DEBIAN/conffiles"
install -m 0755 "$ROOT/deploy/debian/postinst" "$PKG/DEBIAN/postinst"
install -m 0755 "$ROOT/deploy/debian/prerm" "$PKG/DEBIAN/prerm"
install -m 0755 "$ROOT/deploy/debian/postrm" "$PKG/DEBIAN/postrm"

install -d -m 0755 "$ROOT/dist"
OUT=$ROOT/dist/screeno-server_${VERSION}_${ARCH}.deb
dpkg-deb --root-owner-group --build "$PKG" "$OUT"
echo "Fertig: $OUT"
