// Package domain hält die Startwerte aus dem Screeno-Konzept.
// Die Plattform kann sie später zur Einstellung machen.
package domain

import "time"

const (
	// Quer und Hochkant gelten, solange kein Display eine Größe gemeldet hat.
	LandscapeWidth  = 1920
	LandscapeHeight = 1080
	PortraitWidth   = 1080
	PortraitHeight  = 1920

	// MaxRenditionEdge ist die längste Kante, die der Player noch decodiert.
	MaxRenditionEdge = 4096

	// DefaultSpotSeconds ist die Anzeigedauer eines Bildes, wenn der Plan keine nennt.
	DefaultSpotSeconds = 10

	// MaxSpotSeconds ist die maximale Spotlänge. Längeres wird abgelehnt.
	MaxSpotSeconds = 30

	// MaxImageBytes und MaxImageEdge begrenzen den Upload, bevor er decodiert wird.
	MaxImageBytes = 25 << 20
	MaxImageEdge  = 8192

	// MaxVideoBytes begrenzt die Originaldatei, bevor ffmpeg sie wandelt.
	// 256 MB lassen eine hohe Bitrate zu, etwa 30 Sekunden von einer Drohne.
	MaxVideoBytes = 256 << 20

	// MaxLoopItems begrenzt eine Schleife.
	MaxLoopItems = 500

	// MaxWindows begrenzt die Uhrzeiten eines Plans.
	MaxWindows = 48

	// MaxPeriods begrenzt die Zeiträume einer Gruppe.
	MaxPeriods = 24

	// MaxPlaylists begrenzt die benannten Schleifen einer Gruppe.
	MaxPlaylists = 48

	// DefaultTimezone gilt, bis der Standort des Displays eine andere Zone schickt.
	DefaultTimezone = "Europe/Berlin"

	// DefaultGroupName ist die Gruppe, die jeder neue Account bekommt.
	DefaultGroupName = "Alle Geräte"

	// SessionLifetime ist die Lebensdauer einer Kundenanmeldung.
	SessionLifetime = 30 * 24 * time.Hour

	// MaxDeviceLogBytes begrenzt ein hochgeladenes Geräte-Log.
	MaxDeviceLogBytes = 256 << 10

	// MaxDeviceLogReason begrenzt die kurze Fehlerzeile zum Log.
	MaxDeviceLogReason = 200

	// KeepDeviceLogs ist die Zahl der Logs, die je Gerät bleiben.
	KeepDeviceLogs = 8
)

// SpotSeconds rundet die Videolänge auf volle Sekunden auf, innerhalb der Spotlänge.
func SpotSeconds(ms int) int {
	if ms < 1 {
		return 1
	}
	if ms > MaxSpotSeconds*1000 {
		ms = MaxSpotSeconds * 1000
	}
	seconds := (ms + 999) / 1000
	if seconds < 1 {
		return 1
	}
	if seconds > MaxSpotSeconds {
		return MaxSpotSeconds
	}
	return seconds
}
