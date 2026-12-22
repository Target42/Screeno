#!/bin/bash
# Screeno-Server. Hört auf allen Schnittstellen, Port 8090.
# Datenbank und Bilder liegen unter server/data.
set -euo pipefail
cd "$(dirname "$0")/../server"
export SCREEN_ADDR="${SCREEN_ADDR:-:8090}"
echo "Screeno-Server  http://${SCREEN_ADDR}/"
exec go run ./cmd/screeno
