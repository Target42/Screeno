// Package domain hält die Startwerte aus dem Screeno-Konzept.
// Die Plattform kann sie später zur Einstellung machen.
package domain

import "time"

const (
	// Quer ist die Fassung, die jedes Bild bekommt.
	LandscapeWidth  = 1920
	LandscapeHeight = 1080

	// Hochkant entsteht nur aus einer hochkantigen Vorlage.
	PortraitWidth  = 1080
	PortraitHeight = 1920

	// DefaultSpotSeconds ist die Anzeigedauer eines Bildes, wenn der Plan keine nennt.
	DefaultSpotSeconds = 10

	// MaxSpotSeconds ist die maximale Spotlänge. Längeres wird abgelehnt.
	MaxSpotSeconds = 30

	// MaxImageBytes und MaxImageEdge begrenzen den Upload, bevor er decodiert wird.
	MaxImageBytes = 25 << 20
	MaxImageEdge  = 8192

	// MaxLoopItems begrenzt eine Schleife.
	MaxLoopItems = 500

	// MaxWindows begrenzt die Zeitfenster einer Gruppe.
	MaxWindows = 48

	// DefaultTimezone gilt, bis der Standort des Displays eine andere Zone schickt.
	DefaultTimezone = "Europe/Berlin"

	// DefaultGroupName ist die Gruppe, die jeder neue Account bekommt.
	DefaultGroupName = "Alle Geräte"

	// SessionLifetime ist die Lebensdauer einer Kundenanmeldung.
	SessionLifetime = 30 * 24 * time.Hour
)
