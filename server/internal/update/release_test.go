package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	version = "1.1"
	deviceA = "550e8400-e29b-41d4-a716-446655440000"
	deviceB = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
)

func TestOfferGoesToTheNamedDevice(t *testing.T) {
	dir := t.TempDir()
	writeRelease(t, dir, "pi5", ""+
		"stand 1.1\n"+
		"geraet "+deviceA+"\n")
	offer, ok, err := ForDevice(dir, "pi5", "1.0", deviceA)
	if err != nil || !ok {
		t.Fatalf("offer %v %v", ok, err)
	}
	if offer.Version != version || offer.Board != "pi5" || offer.Immediate {
		t.Fatalf("offer %+v", offer)
	}
	_, ok, err = ForDevice(dir, "pi5", "1.0", deviceB)
	if err != nil || ok {
		t.Fatalf("other device %v %v", ok, err)
	}
	_, ok, err = ForDevice(dir, "pi5", version, deviceA)
	if err != nil || ok {
		t.Fatalf("same version %v %v", ok, err)
	}
	_, ok, err = ForDevice(dir, "pi4", "1.0", deviceA)
	if err != nil || ok {
		t.Fatalf("other board %v %v", ok, err)
	}
}

func TestEveryoneAndImmediate(t *testing.T) {
	dir := t.TempDir()
	writeRelease(t, dir, "pi4", ""+
		"# zuerst die kleine Gruppe, hier schon alle\n"+
		"stand "+version+"\n"+
		"alle\n"+
		"sofort "+deviceA+"\n")
	offer, ok, err := ForDevice(dir, "PI4", "1.0", deviceA)
	if err != nil || !ok || !offer.Immediate {
		t.Fatalf("named %+v %v %v", offer, ok, err)
	}
	offer, ok, err = ForDevice(dir, "pi4", "1.0", deviceB)
	if err != nil || !ok || offer.Immediate {
		t.Fatalf("other %+v %v %v", offer, ok, err)
	}
}

func TestMarkImmediateAddsTheDevice(t *testing.T) {
	dir := t.TempDir()
	writeRelease(t, dir, "pi4", "stand "+version+"\nalle")
	if err := MarkImmediate(dir, "pi4", deviceA); err != nil {
		t.Fatal(err)
	}
	offer, ok, err := ForDevice(dir, "pi4", "1.0", deviceA)
	if err != nil || !ok || !offer.Immediate {
		t.Fatalf("after %+v %v %v", offer, ok, err)
	}
	offer, ok, err = ForDevice(dir, "pi4", "1.0", deviceB)
	if err != nil || !ok || offer.Immediate {
		t.Fatalf("other %+v %v %v", offer, ok, err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "updates", "pi4.angebot"))
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkImmediate(dir, "PI4", strings.ToUpper(deviceA)); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "updates", "pi4.angebot"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("erneut geschrieben: %s", after)
	}
	if err := MarkImmediate(dir, "pi4", deviceB); err != nil {
		t.Fatal(err)
	}
	named := t.TempDir()
	writeRelease(t, named, "pi5", "stand "+version+"\ngeraet "+deviceA+"\n")
	if err := MarkImmediate(named, "pi5", deviceB); err == nil {
		t.Fatal("gerät außerhalb")
	}
	if err := MarkImmediate(t.TempDir(), "pi4", deviceA); err == nil {
		t.Fatal("ohne angebot")
	}
}

func TestBrokenReleaseIsAnError(t *testing.T) {
	dir := t.TempDir()
	writeRelease(t, dir, "pi5", "stand "+version+"\nalle\ngeraet "+deviceA+"\n")
	_, ok, err := ForDevice(dir, "pi5", "1.0", deviceA)
	if err == nil || ok {
		t.Fatalf("mixed %v %v", ok, err)
	}
	if err := os.Remove(filepath.Join(dir, "updates", "screeno-"+version+"-pi5-update.img.zst.sig")); err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(dir, "updates", "pi5.angebot"), "stand "+version+"\ngeraet "+deviceA+"\n")
	_, ok, err = ForDevice(dir, "pi5", "1.0", deviceA)
	if err == nil || ok {
		t.Fatalf("missing signature %v %v", ok, err)
	}
	_, ok, err = ForDevice(dir, "pi5", "1.0", deviceB)
	if err != nil || ok {
		t.Fatalf("unrelated device still errors %v %v", ok, err)
	}
}

func TestReleaseNumber(t *testing.T) {
	for _, raw := range []string{"1", "1.0", "1.2.3", "10.0.1"} {
		got, ok := CanonicalVersion("  " + raw + "\n")
		if !ok || got != raw {
			t.Fatalf("%q -> %q %v", raw, got, ok)
		}
	}
	for _, raw := range []string{"", "01", "1.01", "1.2.3.4", "1.0-beta", "v1.0", "0123456789ab"} {
		if _, ok := CanonicalVersion(raw); ok {
			t.Fatalf("%q gilt als Release", raw)
		}
	}
}

func TestBuiltInstant(t *testing.T) {
	got, ok := CanonicalBuilt("  2026-12-15T20:15:03+01:00\n")
	if !ok || got != "2026-12-15T20:15:03+01:00" {
		t.Fatalf("%q %v", got, ok)
	}
	for _, raw := range []string{"", "2026-12-15", "gestern", "0123456789ab", "2019-01-01T00:00:00Z"} {
		if _, ok := CanonicalBuilt(raw); ok {
			t.Fatalf("%q gilt als Zeitpunkt", raw)
		}
	}
}

func TestMissingAngebotOffersNothing(t *testing.T) {
	_, ok, err := ForDevice(t.TempDir(), "pi5", "1.0", deviceA)
	if err != nil || ok {
		t.Fatalf("missing %v %v", ok, err)
	}
}

func writeRelease(t *testing.T, dir, board, text string) {
	t.Helper()
	updates := filepath.Join(dir, "updates")
	if err := os.MkdirAll(updates, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "screeno-" + version + "-" + board + "-update.img.zst"
	writeText(t, filepath.Join(updates, name), "paket")
	writeText(t, filepath.Join(updates, name+".sig"), "sig")
	writeText(t, filepath.Join(updates, board+".angebot"), text)
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
