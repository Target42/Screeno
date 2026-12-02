package totp

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// Vektoren aus RFC 6238, Anhang B, SHA1, auf sechs Stellen gekürzt.
func TestRFC6238SixDigits(t *testing.T) {
	secret := []byte("12345678901234567890")
	cases := []struct {
		at   int64
		code string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}
	for _, tc := range cases {
		got := Code(secret, time.Unix(tc.at, 0))
		if got != tc.code {
			t.Fatalf("t=%d: got %s want %s", tc.at, got, tc.code)
		}
	}
}

func TestMatchesNeighborWindow(t *testing.T) {
	secret := []byte("12345678901234567890")
	at := time.Unix(1_111_111_111, 0)
	code := Code(secret, at)
	if !Matches(secret, code, at.Add(Step)) {
		t.Fatal("code from the previous window should match")
	}
	if Matches(secret, code, at.Add(3*Step)) {
		t.Fatal("code from three windows back should not match")
	}
	if Matches(secret, "000000", at) && code != "000000" {
		t.Fatal("wrong code matched")
	}
}

func TestCanonicalSecret(t *testing.T) {
	raw := []byte("12345678901234567890")
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	canon := enc.EncodeToString(raw)
	padded := base32.StdEncoding.EncodeToString(raw)
	for _, in := range []string{canon, padded, strings.ToLower(canon)} {
		got, decoded, err := CanonicalSecret(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != canon || string(decoded) != string(raw) {
			t.Fatalf("from %q got %q", in, got)
		}
	}
	if _, _, err := CanonicalSecret("kurz"); err == nil {
		t.Fatal("short secret should fail")
	}
	if _, _, err := CanonicalSecret("!!!!!!!!"); err == nil {
		t.Fatal("alphabet should fail")
	}
}
