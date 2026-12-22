// Package display nennt Ausrichtung, Drehung und die Fassung, die der Pi lädt.
//
// Quer ist der Normalfall, Drehung 0. Quer überkopf dreht 180°. Bei Hochkant
// nennt der Kunde, welche Kante des Panels unten liegt. Gedreht wird das Bild,
// nicht das Panel-Menü.
//
// Linke Kante unten: das Panel wurde 90° gegen den Uhrzeigersinn aus der
// Querlage gedreht. Der Player dreht das Bild 90° im Uhrzeigersinn.
// Rechte Kante unten: der Player dreht 270°.
// Obere Kante unten: das Panel steht quer und überkopf, der Player dreht 180°.
package display

import (
	"errors"
	"math"

	"screeno/server/internal/domain"
)

const (
	// Landscape ist quer.
	Landscape = "landscape"
	// Portrait ist hochkant.
	Portrait = "portrait"
	// EdgeLeft ist die linke Kante der Querlage, wenn sie unten liegt.
	EdgeLeft = "left"
	// EdgeRight ist die rechte Kante der Querlage, wenn sie unten liegt.
	EdgeRight = "right"
	// EdgeTop ist die obere Kante der Querlage, wenn sie unten liegt.
	EdgeTop = "top"
	// FitExact ist die Fassung in der Ausrichtung des Geräts.
	FitExact = "exact"
	// FitContain zeigt die andere Fassung vollständig und zentriert, der Rest bleibt schwarz.
	FitContain = "contain"
)

// Panel ist ein gemeldeter Bildschirm. Breite und Höhe sind die HDMI-Größe.
type Panel struct {
	Width       int
	Height      int
	Orientation string
	BottomEdge  string
}

// Frames nennt die Quer- und die Hochkantfassung.
//
// Ohne gemeldete Größe sind das 1920×1080 und 1080×1920. Sonst nimmt jede
// Ausrichtung den Bildschirm mit den meisten Pixeln. Bei Hochkant dreht der
// Player, die Fassung hat deshalb die getauschten Kanten. Fehlt eine
// Ausrichtung, ist ihre Fassung die andere, getauscht, damit dasselbe Panel
// nach dem Drehen noch passt. Kanten über der Player-Grenze werden verkleinert.
func Frames(panels []Panel) (landW, landH, portW, portH int) {
	landW, landH = domain.LandscapeWidth, domain.LandscapeHeight
	portW, portH = domain.PortraitWidth, domain.PortraitHeight
	var bestLand, bestPort int
	var haveLand, havePort bool
	for _, panel := range panels {
		w, h, ok := ScreenPixels(panel.Width, panel.Height)
		if !ok {
			continue
		}
		orient, _, rot, err := Normalize(panel.Orientation, panel.BottomEdge)
		if err != nil {
			continue
		}
		vw, vh := ViewerSize(w, h, rot)
		pixels := vw * vh
		if orient == Portrait {
			if !havePort || pixels > bestPort {
				havePort = true
				bestPort = pixels
				portW, portH = vw, vh
			}
			continue
		}
		if !haveLand || pixels > bestLand {
			haveLand = true
			bestLand = pixels
			landW, landH = vw, vh
		}
	}
	if haveLand && !havePort {
		portW, portH = landH, landW
	}
	if havePort && !haveLand {
		landW, landH = portH, portW
	}
	landW, landH = fitEdge(landW, landH, domain.MaxRenditionEdge)
	portW, portH = fitEdge(portW, portH, domain.MaxRenditionEdge)
	return landW, landH, portW, portH
}

func fitEdge(w, h, maxEdge int) (int, int) {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if w <= maxEdge && h <= maxEdge {
		return w, h
	}
	scale := float64(maxEdge) / float64(w)
	if along := float64(maxEdge) / float64(h); along < scale {
		scale = along
	}
	nw := int(math.Round(float64(w) * scale))
	nh := int(math.Round(float64(h) * scale))
	if nw > maxEdge {
		nw = maxEdge
	}
	if nh > maxEdge {
		nh = maxEdge
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	return nw, nh
}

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
		switch bottomEdge {
		case "":
			return Landscape, "", 0, nil
		case EdgeTop:
			return Landscape, EdgeTop, 180, nil
		default:
			return "", "", 0, ErrEdge
		}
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

// ScreenPixels prüft eine gemeldete Bildgröße. Sie sagt nichts über die Ausrichtung.
func ScreenPixels(width, height int) (int, int, bool) {
	if width < 1 || height < 1 || width > 8192 || height > 8192 {
		return 0, 0, false
	}
	return width, height, true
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
