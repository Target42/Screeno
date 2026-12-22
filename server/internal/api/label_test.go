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

func TestStorageLabelUsesGermanUnits(t *testing.T) {
	free := int64(8_388_608_000)
	total := int64(8_912_896_000)
	images := int64(12)
	videos := int64(3)
	dev := store.Device{DiskFree: &free, DiskTotal: &total, ImageCount: &images, VideoCount: &videos}
	if got := storageLabel(dev); got != "7,8 GB von 8,3 GB frei · 12 Bilder · 3 Videos" {
		t.Fatalf("anzeige %q", got)
	}
	one := int64(1)
	small := int64(512 * 1024 * 1024)
	dev = store.Device{DiskFree: &small, ImageCount: &one, VideoCount: &one}
	if got := storageLabel(dev); got != "512 MB frei · 1 Bild · 1 Video" {
		t.Fatalf("klein %q", got)
	}
	dev = store.Device{}
	if got := storageLabel(dev); got != "" {
		t.Fatalf("ohne meldung %q", got)
	}
}
