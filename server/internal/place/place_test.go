package place

import (
	"errors"
	"testing"

	"screeno/server/internal/domain"
)

func TestParse(t *testing.T) {
	got, err := Parse("  Musterstraße 1, Berlin  ", 52.5, 13.4, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Address != "Musterstraße 1, Berlin" || got.Timezone != domain.DefaultTimezone || !got.Set {
		t.Fatalf("%+v", got)
	}
	if _, err := Parse("", 52.5, 13.4, ""); !errors.Is(err, ErrAddress) {
		t.Fatalf("address: %v", err)
	}
	if _, err := Parse("Berlin", 91, 13.4, ""); !errors.Is(err, ErrPoint) {
		t.Fatalf("lat: %v", err)
	}
	if _, err := Parse("Berlin", 52.5, 181, ""); !errors.Is(err, ErrPoint) {
		t.Fatalf("lon: %v", err)
	}
	if _, err := Parse("Wien", 48.2, 16.4, "Europa/Wien"); !errors.Is(err, ErrTimezone) {
		t.Fatalf("zone: %v", err)
	}
	got, err = Parse("Wien", 48.2, 16.4, "Europe/Vienna")
	if err != nil || got.Timezone != "Europe/Vienna" {
		t.Fatalf("%+v %v", got, err)
	}
}
