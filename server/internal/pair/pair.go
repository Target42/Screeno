// Package pair ordnet einen abgetippten Code dem einen Gerät zu, das ihn gerade zeigt.
package pair

import (
	"errors"
	"strings"
	"time"

	"screeno/server/internal/totp"
)

var (
	// ErrBadCode meint etwas, das keine sechs Ziffern sind.
	ErrBadCode = errors.New("pair: code")
	// ErrNone meint, kein wartendes Gerät zeigt diesen Code.
	ErrNone = errors.New("pair: none")
	// ErrAmbiguous meint, mehr als ein Gerät zeigt ihn im selben Fenster.
	ErrAmbiguous = errors.New("pair: ambiguous")
)

// Candidate ist ein Gerät, das online auf eine Kopplung wartet.
type Candidate struct {
	ID     string
	Secret []byte
}

// Match prüft den Code gegen alle wartenden Geräte.
// Trifft er genau eines, kommt dessen ID zurück.
func Match(cands []Candidate, code string, now time.Time) (string, error) {
	code = strings.TrimSpace(code)
	if len(code) != totp.Digits || !digits(code) {
		return "", ErrBadCode
	}
	var hits []string
	for _, c := range cands {
		if totp.Matches(c.Secret, code, now) {
			hits = append(hits, c.ID)
		}
	}
	switch len(hits) {
	case 0:
		return "", ErrNone
	case 1:
		return hits[0], nil
	default:
		return "", ErrAmbiguous
	}
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
