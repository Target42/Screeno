# Gemeinsame Modellnamen für Kartendatei und Stick.
# Ein Image enthält nur den Gerätbaum seines Modells.

board_ok() {
  case "$1" in
    pi4|pi5) return 0 ;;
  esac
  echo "Unbekanntes Modell: $1" >&2
  echo "Möglich sind pi4 und pi5." >&2
  return 1
}

board_label() {
  case "$1" in
    pi4) printf '%s\n' "Raspberry Pi 4" ;;
    pi5) printf '%s\n' "Raspberry Pi 5" ;;
  esac
}

# Präfix der Gerätbäume, die auf diesem Modell starten.
board_dtb_prefix() {
  case "$1" in
    pi4) printf '%s\n' bcm2711 ;;
    pi5) printf '%s\n' bcm2712 ;;
  esac
}

# Gerätbaum, ohne den dieses Modell nicht startet.
board_dtb() {
  case "$1" in
    pi4) printf '%s\n' bcm2711-rpi-4-b.dtb ;;
    pi5) printf '%s\n' bcm2712-rpi-5-b.dtb ;;
  esac
}
