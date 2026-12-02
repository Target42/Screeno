package pair

import (
	"errors"
	"testing"
	"time"

	"screeno/server/internal/totp"
)

func TestMatchOne(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1_700_000_000, 0)
	id, err := Match([]Candidate{{ID: "a", Secret: secret}}, totp.Code(secret, now), now)
	if err != nil || id != "a" {
		t.Fatalf("id %q err %v", id, err)
	}
}

func TestMatchAmbiguous(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1_700_000_000, 0)
	_, err := Match([]Candidate{
		{ID: "a", Secret: secret},
		{ID: "b", Secret: secret},
	}, totp.Code(secret, now), now)
	if !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("err %v", err)
	}
}

func TestMatchNoneAndGarbage(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	_, err := Match(nil, "123456", now)
	if !errors.Is(err, ErrNone) {
		t.Fatalf("err %v", err)
	}
	_, err = Match(nil, "12 456", now)
	if !errors.Is(err, ErrBadCode) {
		t.Fatalf("err %v", err)
	}
}
