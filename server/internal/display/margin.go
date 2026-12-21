// Freier Rand um einen Spot. Dieselbe Rechnung wie der Player:
// die Vorlage sitzt in der Fassung, die Fassung sitzt auf der Betrachterfläche.

package display

import "math"

// MinBar ist die schmalste Kante, in die der Player noch Text setzt.
const MinBar = 96

// Rect ist ein Ausschnitt in Pixeln.
type Rect struct {
	X, Y, W, H int
}

// Bars ist der freie Rand um den Spot, in Pixeln der Betrachterfläche.
type Bars struct {
	Left, Right, Top, Bottom int
}

// ViewerSize ist die Fläche, die der Betrachter sieht. Bei Hochkant dreht der Player,
// Breite und Höhe der HDMI-Meldung tauschen dann. Quer und quer überkopf behalten sie.
func ViewerSize(screenW, screenH, rotation int) (int, int) {
	if rotation == 90 || rotation == 270 {
		return screenH, screenW
	}
	return screenW, screenH
}

// Letterbox setzt die Quelle vollständig und zentriert in die Fläche.
func Letterbox(srcW, srcH, dstW, dstH int) Rect {
	if srcW < 1 || srcH < 1 || dstW < 1 || dstH < 1 {
		return Rect{W: dstW, H: dstH}
	}
	scale := float64(dstW) / float64(srcW)
	if along := float64(dstH) / float64(srcH); along < scale {
		scale = along
	}
	nw := int(math.Round(float64(srcW) * scale))
	nh := int(math.Round(float64(srcH) * scale))
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	if nw > dstW {
		nw = dstW
	}
	if nh > dstH {
		nh = dstH
	}
	return Rect{X: (dstW - nw) / 2, Y: (dstH - nh) / 2, W: nw, H: nh}
}

// DestRect legt die Fassung auf die Fläche. Exact füllt sie, Contain lässt den Rest frei.
func DestRect(contain bool, sw, sh, dw, dh int) Rect {
	if sw < 1 || sh < 1 || dw < 1 || dh < 1 {
		return Rect{}
	}
	if !contain {
		return Rect{W: dw, H: dh}
	}
	w, h := dw, dh
	if int64(dw)*int64(sh) <= int64(dh)*int64(sw) {
		h = int(int64(dw) * int64(sh) / int64(sw))
		if h < 1 {
			h = 1
		}
	} else {
		w = int(int64(dh) * int64(sw) / int64(sh))
		if w < 1 {
			w = 1
		}
	}
	if w > dw {
		w = dw
	}
	if h > dh {
		h = dh
	}
	return Rect{X: (dw - w) / 2, Y: (dh - h) / 2, W: w, H: h}
}

// ContentOnScreen legt den sichtbaren Spot auf die Betrachterfläche.
func ContentOnScreen(fileW, fileH, sourceW, sourceH, canvasW, canvasH int, contain bool) Rect {
	inner := Rect{W: fileW, H: fileH}
	if sourceW > 0 && sourceH > 0 {
		inner = Letterbox(sourceW, sourceH, fileW, fileH)
	}
	dest := DestRect(contain, fileW, fileH, canvasW, canvasH)
	if fileW < 1 || fileH < 1 || dest.W < 1 || dest.H < 1 {
		return dest
	}
	w := inner.W * dest.W / fileW
	h := inner.H * dest.H / fileH
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return Rect{
		X: dest.X + inner.X*dest.W/fileW,
		Y: dest.Y + inner.Y*dest.H/fileH,
		W: w,
		H: h,
	}
}

// FreeBars misst den Rand um den Spot.
func FreeBars(content Rect, canvasW, canvasH int) Bars {
	left := content.X
	top := content.Y
	right := canvasW - content.X - content.W
	bottom := canvasH - content.Y - content.H
	if left < 0 {
		left = 0
	}
	if right < 0 {
		right = 0
	}
	if top < 0 {
		top = 0
	}
	if bottom < 0 {
		bottom = 0
	}
	return Bars{Left: left, Right: right, Top: top, Bottom: bottom}
}

// Side ist der schmalere der beiden seitlichen Streifen.
func (b Bars) Side() int {
	if b.Left < b.Right {
		return b.Left
	}
	return b.Right
}

// Cap ist der schmalere der beiden waagerechten Streifen.
func (b Bars) Cap() int {
	if b.Top < b.Bottom {
		return b.Top
	}
	return b.Bottom
}

// Usable sagt, ob der Player in den Rand schreiben kann.
func (b Bars) Usable() bool {
	return (b.Left >= MinBar && b.Right >= MinBar) || (b.Top >= MinBar && b.Bottom >= MinBar)
}
