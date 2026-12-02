// Package totp bildet den sechsstelligen Kopplungscode.
//
// Der Pi rechnet denselben Wert aus Geheimnis und Uhrzeit. HMAC-SHA1 über den
// 8-Byte-Zähler (Unixzeit geteilt durch 30, Big Endian), dynamische Kürzung
// nach RFC 4226, sechs Dezimalstellen. Das Geheimnis auf der Leitung ist
// Base32 nach RFC 4648, ohne Pflicht zum Padding.
package totp

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// Step ist die Länge eines Zeitfensters.
	Step = 30 * time.Second
	// Digits ist die Länge des Codes, den der Kunde abtippt.
	Digits = 6
	// Skew lässt beim Prüfen ein Fenster vor und nach dem aktuellen zu,
	// damit der Code an der Grenze und während des Eintippens noch gilt.
	Skew = 1
	// Freshness ist die Zeit, in der ein Gerät als wartend gilt.
	// Sie deckt das aktuelle Fenster und je ein Nachbarfenster ab.
	Freshness = Step * time.Duration(2*Skew+1)
)

// ErrSecret meint ein Geheimnis, das kein gültiges Base32 ist oder die falsche Länge hat.
var ErrSecret = errors.New("totp: geheimnis ungültig")

// CanonicalSecret normalisiert Base32 und liefert die Rohbytes für HMAC.
// Akzeptiert werden 16 bis 64 Byte, Groß- und Kleinschreibung, mit oder ohne Padding.
func CanonicalSecret(s string) (string, []byte, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimRight(s, "=")
	if s == "" {
		return "", nil, ErrSecret
	}
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	raw, err := enc.DecodeString(s)
	if err != nil || len(raw) < 16 || len(raw) > 64 {
		return "", nil, ErrSecret
	}
	return enc.EncodeToString(raw), raw, nil
}

// Decode liest ein bereits kanonisches Geheimnis aus der Datenbank.
func Decode(canonical string) ([]byte, error) {
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(canonical)
	if err != nil || len(raw) < 16 {
		return nil, ErrSecret
	}
	return raw, nil
}

// Code ist der Code des Zeitfensters, in dem now liegt. Der Pi zeigt diesen Wert.
func Code(secret []byte, now time.Time) string {
	return hotp(secret, uint64(now.Unix()/int64(Step/time.Second)), Digits)
}

// Matches prüft den Code gegen das aktuelle Fenster und die Nachbarfenster.
func Matches(secret []byte, code string, now time.Time) bool {
	if len(secret) == 0 || len(code) != Digits {
		return false
	}
	for delta := -Skew; delta <= Skew; delta++ {
		got := Code(secret, now.Add(time.Duration(delta)*Step))
		if subtle.ConstantTimeCompare([]byte(got), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

func hotp(secret []byte, counter uint64, digits int) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off])&0x7f)<<24 |
		uint32(sum[off+1])<<16 |
		uint32(sum[off+2])<<8 |
		uint32(sum[off+3])
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, bin%mod)
}
