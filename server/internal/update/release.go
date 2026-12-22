// Package update liest veröffentlichte Stände aus dem Datenverzeichnis.
//
// Die Pakete aus dem Image-Build liegen unter updates/, neben der Signatur:
//
//	updates/screeno-<stand>-<pi4|pi5>-update.img.zst
//	updates/screeno-<stand>-<pi4|pi5>-update.img.zst.sig
//
// Welcher Stand gilt, steht in updates/pi4.angebot oder updates/pi5.angebot.
// Ohne diese Datei geht ein abgelegtes Paket an niemanden.
//
//	stand 1.1
//	geraet 550e8400-e29b-41d4-a716-446655440000
//	sofort
//
// `alle` statt der geraet-Zeilen gibt den Stand an jedes Gerät dieses Modells.
// `sofort` holt ihn ohne das nächtliche Fenster, allein oder mit einer UUID.
// Leere Zeilen und Zeilen mit # am Anfang werden übergangen.
package update

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Offer ist der Stand, den ein Gerät laden soll.
type Offer struct {
	Version   string
	Board     string
	Package   string
	Signature string
	Immediate bool
}

// CanonicalVersion akzeptiert eine Release-Nummer: 1, 1.0 oder 1.2.3.
// Jeder Teil ist 0 oder eine Zahl ohne führende Null, höchstens vier Stellen.
func CanonicalVersion(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 14 {
		return "", false
	}
	parts := strings.Split(raw, ".")
	if len(parts) > 3 {
		return "", false
	}
	for _, part := range parts {
		if part == "" || len(part) > 4 {
			return "", false
		}
		if part[0] == '0' && len(part) > 1 {
			return "", false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return "", false
			}
		}
	}
	return raw, true
}

// CanonicalBuilt akzeptiert den Zeitpunkt des Stands, wie ihn der Build schreibt.
// 2026-12-15T20:15:03+01:00 oder mit Z. Ein Git-Hash ist keiner.
func CanonicalBuilt(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 40 {
		return "", false
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "", false
	}
	if t.Year() < 2020 || t.Year() > 2100 {
		return "", false
	}
	return t.Format(time.RFC3339), true
}

// CanonicalBoard akzeptiert die Modelle des Image-Builds.
func CanonicalBoard(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pi4", "pi5":
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
}

// ForDevice liefert den Stand, den dieses Gerät noch nicht läuft.
// Fehlende Angebotsdatei, ein anderes Gerät oder derselbe Stand ergeben kein Angebot.
// Eine kaputte Angebotsdatei oder ein fehlendes Paket ist ein Fehler, die Abfrage bleibt trotzdem gültig.
func ForDevice(dataDir, board, running, deviceID string) (Offer, bool, error) {
	board, bok := CanonicalBoard(board)
	deviceID, idok := canonicalUUID(deviceID)
	running, rok := CanonicalVersion(running)
	if !bok || !idok || !rok {
		return Offer{}, false, nil
	}
	rel, found, err := readRelease(dataDir, board)
	if err != nil || !found {
		return Offer{}, false, err
	}
	if !rel.allows(deviceID) {
		return Offer{}, false, nil
	}
	if running == rel.version {
		return Offer{}, false, nil
	}
	pkg, sig, err := artifacts(dataDir, rel.version, board)
	if err != nil {
		return Offer{}, false, err
	}
	return Offer{
		Version:   rel.version,
		Board:     board,
		Package:   pkg,
		Signature: sig,
		Immediate: rel.immediate(deviceID),
	}, true, nil
}

type release struct {
	version  string
	everyone bool
	devices  map[string]struct{}
	allSoon  bool
	soon     map[string]struct{}
}

func (r release) allows(deviceID string) bool {
	if r.everyone {
		return true
	}
	_, ok := r.devices[deviceID]
	return ok
}

func (r release) immediate(deviceID string) bool {
	if r.allSoon {
		return true
	}
	_, ok := r.soon[deviceID]
	return ok
}

// MarkImmediate merkt ein Gerät für den Neustart ohne das nächtliche Fenster vor.
// Das Angebot und die übrigen Zeilen bleiben. Fehlt die Datei oder ist das Gerät
// nicht darin, kommt ein Fehler. Steht der Neustart schon auf sofort, bleibt die
// Datei unverändert.
func MarkImmediate(dataDir, board, deviceID string) error {
	board, bok := CanonicalBoard(board)
	deviceID, idok := canonicalUUID(deviceID)
	if !bok || !idok {
		return fmt.Errorf("angebot: eingabe")
	}
	rel, found, err := readRelease(dataDir, board)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("angebot %s: datei fehlt", board)
	}
	if !rel.allows(deviceID) {
		return fmt.Errorf("angebot %s: gerät ist nicht im stand", board)
	}
	if rel.immediate(deviceID) {
		return nil
	}
	root, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	path := filepath.Join(root, "updates", board+".angebot")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("angebot %s: %w", board, err)
	}
	line := "sofort " + deviceID + "\n"
	if len(data)+len(line) > 64*1024 {
		return fmt.Errorf("angebot %s: datei ist zu groß", board)
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	data = append(data, line...)
	if err := replaceFile(path, data); err != nil {
		return fmt.Errorf("angebot %s: %w", board, err)
	}
	return nil
}

func replaceFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".angebot-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		if rm := os.Remove(path); rm != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	ok = true
	return nil
}

func readRelease(dataDir, board string) (release, bool, error) {
	root, err := filepath.Abs(dataDir)
	if err != nil {
		return release{}, false, err
	}
	path := filepath.Join(root, "updates", board+".angebot")
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return release{}, false, nil
		}
		return release{}, false, fmt.Errorf("angebot %s: %w", board, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
	if err != nil {
		return release{}, false, fmt.Errorf("angebot %s: %w", board, err)
	}
	if len(data) > 64*1024 {
		return release{}, false, fmt.Errorf("angebot %s: datei ist zu groß", board)
	}
	rel, err := parseRelease(board, data)
	if err != nil {
		return release{}, false, err
	}
	return rel, true, nil
}

func parseRelease(board string, data []byte) (release, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	rel := release{devices: map[string]struct{}{}, soon: map[string]struct{}{}}
	var sawStand, sawAlle bool
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		switch fields[0] {
		case "stand":
			if len(fields) != 2 || sawStand {
				return release{}, fmt.Errorf("angebot %s: zeile stand", board)
			}
			version, ok := CanonicalVersion(fields[1])
			if !ok {
				return release{}, fmt.Errorf("angebot %s: stand ungültig", board)
			}
			rel.version = version
			sawStand = true
		case "geraet":
			if len(fields) != 2 || sawAlle {
				return release{}, fmt.Errorf("angebot %s: zeile geraet", board)
			}
			id, ok := canonicalUUID(fields[1])
			if !ok {
				return release{}, fmt.Errorf("angebot %s: geraet ungültig", board)
			}
			rel.devices[id] = struct{}{}
		case "alle":
			if len(fields) != 1 || sawAlle || len(rel.devices) > 0 {
				return release{}, fmt.Errorf("angebot %s: alle und geraet", board)
			}
			rel.everyone = true
			sawAlle = true
		case "sofort":
			if len(fields) == 1 {
				rel.allSoon = true
				continue
			}
			if len(fields) != 2 {
				return release{}, fmt.Errorf("angebot %s: zeile sofort", board)
			}
			id, ok := canonicalUUID(fields[1])
			if !ok {
				return release{}, fmt.Errorf("angebot %s: sofort ungültig", board)
			}
			rel.soon[id] = struct{}{}
		default:
			return release{}, fmt.Errorf("angebot %s: unbekannte zeile", board)
		}
	}
	if !sawStand {
		return release{}, fmt.Errorf("angebot %s: stand fehlt", board)
	}
	if !rel.everyone && len(rel.devices) == 0 {
		return release{}, fmt.Errorf("angebot %s: kein gerät", board)
	}
	for id := range rel.soon {
		if !rel.allows(id) {
			return release{}, fmt.Errorf("angebot %s: sofort nennt ein gerät außerhalb", board)
		}
	}
	return rel, nil
}

func artifacts(dataDir, version, board string) (string, string, error) {
	pkg, err := artifactPath(dataDir, version, board, false)
	if err != nil {
		return "", "", err
	}
	sig, err := artifactPath(dataDir, version, board, true)
	if err != nil {
		return "", "", err
	}
	if err := nonempty(pkg, board, "paket"); err != nil {
		return "", "", err
	}
	if err := nonempty(sig, board, "signatur"); err != nil {
		return "", "", err
	}
	return pkg, sig, nil
}

func artifactPath(dataDir, version, board string, signature bool) (string, error) {
	name := fmt.Sprintf("screeno-%s-%s-update.img.zst", version, board)
	if signature {
		name += ".sig"
	}
	root, err := filepath.Abs(dataDir)
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, "updates", name)
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("angebot %s: pfad", board)
	}
	return full, nil
}

func nonempty(path, board, kind string) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("angebot %s: %s fehlt", board, kind)
		}
		return fmt.Errorf("angebot %s: %w", board, err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("angebot %s: %s ist leer", board, kind)
	}
	return nil
}

func canonicalUUID(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	parts := strings.Split(s, "-")
	if len(parts) != 5 {
		return "", false
	}
	lens := []int{8, 4, 4, 4, 12}
	for i, p := range parts {
		if len(p) != lens[i] {
			return "", false
		}
		for _, r := range p {
			switch {
			case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
			default:
				return "", false
			}
		}
	}
	return strings.Join(parts, "-"), true
}
