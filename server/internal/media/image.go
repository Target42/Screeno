// Package media macht aus einem Upload die Fassungen, die der Pi abholt.
//
// Jedes Bild bekommt eine Querfassung. Ist die Vorlage nach dem Ausrichten
// höher als breit, entsteht dazu eine Hochkantfassung. Die Kanten nennt der
// Aufrufer. Das Bild wird vollständig hineingesetzt und zentriert, der Rest
// ist schwarz.
package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"os"

	"github.com/disintegration/imageorient"
	xdraw "golang.org/x/image/draw"

	"screeno/server/internal/domain"
)

var (
	// ErrFormat meint eine Datei, die kein JPEG und kein PNG ist.
	ErrFormat = errors.New("media: format")
	// ErrTooLarge meint eine Datei über der Byte-Grenze.
	ErrTooLarge = errors.New("media: size")
	// ErrEdge meint eine Kante über der Pixel-Grenze.
	ErrEdge = errors.New("media: edge")
	// ErrConvert meint ein Bild, das sich nicht in eine Fassung wandeln lässt.
	ErrConvert = errors.New("media: convert")
)

// Result sind die gespeicherten Fassungen. Portrait ist nil, wenn die Vorlage nicht hochkant ist.
type Result struct {
	Format       string
	SourceWidth  int
	SourceHeight int
	Landscape    []byte
	Portrait     []byte
	// DurationMs ist 0 bei einem Bild. Bei einem Video ist es die Spieldauer.
	DurationMs int
}

// ContentType ist der Typ beider Fassungen.
func (r Result) ContentType() string {
	switch r.Format {
	case "png":
		return "image/png"
	case "mp4":
		return "video/mp4"
	default:
		return "image/jpeg"
	}
}

// Ext ist die Dateiendung ohne Punkt.
func (r Result) Ext() string {
	switch r.Format {
	case "png":
		return "png"
	case "mp4":
		return "mp4"
	default:
		return "jpg"
	}
}

// Convert prüft und wandelt die hochgeladenen Bytes auf die Standardfassung.
func Convert(data []byte) (Result, error) {
	return ConvertTo(data, domain.LandscapeWidth, domain.LandscapeHeight, domain.PortraitWidth, domain.PortraitHeight)
}

// ConvertTo prüft und wandelt auf die genannten Fassungen.
func ConvertTo(data []byte, landW, landH, portW, portH int) (Result, error) {
	if landW < 1 || landH < 1 || portW < 1 || portH < 1 ||
		landW > domain.MaxRenditionEdge || landH > domain.MaxRenditionEdge ||
		portW > domain.MaxRenditionEdge || portH > domain.MaxRenditionEdge {
		return Result{}, ErrConvert
	}
	if len(data) == 0 || len(data) > domain.MaxImageBytes {
		return Result{}, ErrTooLarge
	}
	format, ok := sniff(data)
	if !ok {
		return Result{}, ErrFormat
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrConvert
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > domain.MaxImageEdge || cfg.Height > domain.MaxImageEdge {
		return Result{}, ErrEdge
	}

	img, _, err := imageorient.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrConvert
	}
	bounds := img.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw < 1 || sh < 1 || sw > domain.MaxImageEdge || sh > domain.MaxImageEdge {
		return Result{}, ErrEdge
	}

	landscape, err := encode(letterbox(img, landW, landH), format)
	if err != nil {
		return Result{}, ErrConvert
	}
	res := Result{
		Format:       format,
		SourceWidth:  sw,
		SourceHeight: sh,
		Landscape:    landscape,
	}
	if sh > sw {
		portrait, err := encode(letterbox(img, portW, portH), format)
		if err != nil {
			return Result{}, ErrConvert
		}
		res.Portrait = portrait
	}
	return res, nil
}

func sniff(b []byte) (string, bool) {
	if len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff {
		return "jpeg", true
	}
	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if len(b) >= len(pngSig) && bytes.Equal(b[:len(pngSig)], pngSig) {
		return "png", true
	}
	return "", false
}

func letterbox(src image.Image, dstW, dstH int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)

	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	scale := float64(dstW) / float64(sw)
	if h := float64(dstH) / float64(sh); h < scale {
		scale = h
	}
	nw := int(math.Round(float64(sw) * scale))
	nh := int(math.Round(float64(sh) * scale))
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

	scaled := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, sb, draw.Over, nil)
	ox := (dstW - nw) / 2
	oy := (dstH - nh) / 2
	draw.Draw(dst, image.Rect(ox, oy, ox+nw, oy+nh), scaled, image.Point{}, draw.Over)
	return dst
}

// ImageSize liest Breite und Höhe eines JPEG oder PNG, ohne das ganze Bild zu wandeln.
func ImageSize(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, err
	}
	if cfg.Width < 1 || cfg.Height < 1 {
		return 0, 0, ErrConvert
	}
	return cfg.Width, cfg.Height, nil
}

func encode(img image.Image, format string) ([]byte, error) {
	var buf bytes.Buffer
	var err error
	if format == "png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
