// Package place prüft einen Standort: Adresse, Punkt und Zeitzone.
// Ohne Zeitzone gilt Europe/Berlin. Aus den Koordinaten wird keine Zone geraten.
package place

import (
	"errors"
	"math"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"screeno/server/internal/domain"
)

var (
	// ErrAddress meint eine fehlende oder zu lange Adresse.
	ErrAddress = errors.New("place: address")
	// ErrPoint meint Koordinaten außerhalb der Karte oder eine fehlende Angabe.
	ErrPoint = errors.New("place: point")
	// ErrTimezone meint einen Namen, den die Zeitzonendaten nicht kennen.
	ErrTimezone = errors.New("place: timezone")
)

// Place ist ein gespeicherter Standort. Set ist falsch, solange keiner liegt.
type Place struct {
	Address   string
	Latitude  float64
	Longitude float64
	Timezone  string
	Set       bool
}

// Parse prüft die Eingabe. Eine leere Zeitzone wird Europe/Berlin.
func Parse(address string, latitude, longitude float64, timezone string) (Place, error) {
	address = strings.TrimSpace(address)
	if address == "" || utf8.RuneCountInString(address) > 200 {
		return Place{}, ErrAddress
	}
	if math.IsNaN(latitude) || math.IsNaN(longitude) || math.IsInf(latitude, 0) || math.IsInf(longitude, 0) ||
		latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180 {
		return Place{}, ErrPoint
	}
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		timezone = domain.DefaultTimezone
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return Place{}, ErrTimezone
	}
	return Place{
		Address:   address,
		Latitude:  latitude,
		Longitude: longitude,
		Timezone:  loc.String(),
		Set:       true,
	}, nil
}
