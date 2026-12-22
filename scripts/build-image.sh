#!/bin/bash
# Baut Kartendateien, Update-Pakete und USB-Sticks, wie der Image-Workflow.
#
# Aufruf: build-image.sh [pi4|pi5 ...]
# Ein Modell geht als Argument. Ohne Argument entstehen beide.
#
# Läuft auf Linux. Root holen die aufgerufenen Skripte selbst.
# SCREENO_SERVER ist die Adresse, die der Pi aufruft.
# Der private Schlüssel kommt aus SCREENO_SIGNING_KEY, aus
# SCREENO_SIGNING_KEY_FILE oder aus /etc/screeno/signing.pem.
# SCREENO_DEBUG=1 schaltet SSH ein und legt die Startmeldungen auf HDMI.
# Der öffentliche Schlüssel steht in SCREENO_DEBUG_SSH_KEY oder in der
# Datei SCREENO_DEBUG_SSH_KEY_FILE. Ohne SCREENO_DEBUG bleibt SSH aus.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

if [ "$(uname -s)" != Linux ]; then
  echo "Das Image wird auf Linux gebaut." >&2
  exit 1
fi

umask 077
case "${SCREENO_DEBUG:-}" in
  true|True|TRUE|1|yes|YES) export SCREENO_DEBUG=1 ;;
esac

key=
cleanup() {
  if [ -n "$key" ]; then
    rm -f "$key"
  fi
}
trap cleanup EXIT

# Der Schlüssel liegt nur für den Bau in einer Datei mit engem Zugriff.
# Danach ist sie weg. Liegt er schon als Datei vor, bleibt diese unangetastet.
if [ -n "${SCREENO_SIGNING_KEY:-}" ]; then
  key=$(mktemp)
  printf '%s\n' "${SCREENO_SIGNING_KEY}" > "$key"
  export SCREENO_SIGNING_KEY_FILE=$key
fi

bash image/build.sh "$@"
bash image/stick.sh "$@"
echo "Fertig: $ROOT/image/out"
