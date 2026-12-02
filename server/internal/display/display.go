// Package display nennt Ausrichtung, Drehung und die Fassung, die der Pi lädt.
//
// Quer ist der Normalfall, Drehung 0. Bei Hochkant nennt der Kunde, welche
// Kante des Panels unten liegt. Gedreht wird das Bild, nicht das Panel-Menü.
//
// Linke Kante unten: das Panel wurde 90° gegen den Uhrzeigersinn aus der
// Querlage gedreht. Der Player dreht das Bild 90° im Uhrzeigersinn.
// Rechte Kante unten: der Player dreht 270°.
package display

import "errors"

const (
	// Landscape ist quer.
	Landscape = "landscape"
	// Portrait ist hochkant.
	Portrait = "portrait"
	// EdgeLeft ist die linke Kante der Querlage, wenn sie unten liegt.
	EdgeLeft = "left"
	// EdgeRight ist die rechte Kante der Querlage, wenn sie unten liegt.
	EdgeRight = "right"
	// FitExact ist die Fassung in der Ausrichtung des Geräts.
	FitExact = "exact"
	// FitContain zeigt die andere Fassung vollständig und zentriert, der Rest bleibt schwarz.
	FitContain = "contain"
)

var (
	// ErrOrientation meint etwas anderes als quer oder hochkant.
	ErrOrientation = errors.New("display: orientation")
	// ErrEdge meint eine fehlende oder überzählige Kante.
	ErrEdge = errors.New("display: edge")
)

// Normalize prüft die Ausrichtung und liefert die Drehung im Uhrzeigersinn.
func Normalize(orientation, bottomEdge string) (string, string, int, error) {
	switch orientation {
	case Landscape:
		if bottomEdge != "" {
			return "", "", 0, ErrEdge
		}
		return Landscape, "", 0, nil
	case Portrait:
		switch bottomEdge {
		case EdgeLeft:
			return Portrait, EdgeLeft, 90, nil
		case EdgeRight:
			return Portrait, EdgeRight, 270, nil
		default:
			return "", "", 0, ErrEdge
		}
	default:
		return "", "", 0, ErrOrientation
	}
}

// Rendition wählt die Datei zur Ausrichtung. Fehlt die Hochkantfassung, bleibt das Querbild, vollständig und zentriert.
func Rendition(orientation string, hasPortrait bool) (variant, fit string) {
	if orientation == Portrait && hasPortrait {
		return Portrait, FitExact
	}
	if orientation == Portrait {
		return Landscape, FitContain
	}
	return Landscape, FitExact
}
