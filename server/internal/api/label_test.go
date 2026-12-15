package api

import (
	"testing"

	"screeno/server/internal/store"
)

func TestSoftwareLabelShowsWhenItWasBuilt(t *testing.T) {
	dev := store.Device{
		SoftwareVersion: "1.0",
		Board:           "pi4",
		SoftwareBuilt:   "2026-12-15T20:15:03+01:00",
	}
	if got := softwareLabel(dev); got != "1.0 vom 15.12.2026 20:15 · Pi 4" {
		t.Fatalf("anzeige %q", got)
	}
	dev.Board = "pi5"
	if got := softwareLabel(dev); got != "1.0 vom 15.12.2026 20:15 · Pi 5" {
		t.Fatalf("pi 5 %q", got)
	}
	dev.SoftwareBuilt = ""
	dev.Board = "pi4"
	if got := softwareLabel(dev); got != "1.0 · Pi 4" {
		t.Fatalf("ohne zeitpunkt %q", got)
	}
	dev.SoftwareVersion = ""
	if got := softwareLabel(dev); got != "—" {
		t.Fatalf("leer %q", got)
	}
}
