package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"testing"

	"screeno/server/internal/domain"
)

func TestLandscapeJPEG(t *testing.T) {
	src := solid(60, 30, color.RGBA{0, 0, 255, 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	res, err := Convert(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != "jpeg" || res.Portrait != nil {
		t.Fatalf("format %s portrait %v", res.Format, res.Portrait != nil)
	}
	if res.SourceWidth != 60 || res.SourceHeight != 30 {
		t.Fatalf("source %dx%d", res.SourceWidth, res.SourceHeight)
	}
	img := mustDecode(t, res.Landscape)
	if img.Bounds().Dx() != domain.LandscapeWidth || img.Bounds().Dy() != domain.LandscapeHeight {
		t.Fatalf("bounds %v", img.Bounds())
	}
}

func TestConvertToScreen(t *testing.T) {
	src := solid(400, 200, color.RGBA{0, 128, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	res, err := ConvertTo(buf.Bytes(), 1280, 720, 720, 1280)
	if err != nil {
		t.Fatal(err)
	}
	img := mustDecode(t, res.Landscape)
	if img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 720 {
		t.Fatalf("bounds %v", img.Bounds())
	}
	if res.Portrait != nil {
		t.Fatal("landscape source has a portrait rendition")
	}
}

func TestRejectsFormatSizeAndEdge(t *testing.T) {
	if _, err := Convert([]byte("GIF89a")); !errors.Is(err, ErrFormat) {
		t.Fatalf("gif: %v", err)
	}
	big := make([]byte, domain.MaxImageBytes+1)
	big[0], big[1], big[2] = 0xff, 0xd8, 0xff
	if _, err := Convert(big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("size: %v", err)
	}
	if _, err := Convert(pngHeader(9000, 10)); !errors.Is(err, ErrEdge) {
		t.Fatalf("edge: %v", err)
	}
	if _, err := Convert([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00}); !errors.Is(err, ErrConvert) {
		t.Fatalf("broken png: %v", err)
	}
}

func solid(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

func mustDecode(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := pngDecodeOrJPEG(b)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func pngDecodeOrJPEG(b []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}

func pngHeader(width, height uint32) []byte {
	payload := make([]byte, 13)
	binary.BigEndian.PutUint32(payload[0:4], width)
	binary.BigEndian.PutUint32(payload[4:8], height)
	payload[8] = 8
	payload[9] = 2
	var chunk bytes.Buffer
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(payload)))
	chunk.Write(n[:])
	chunk.WriteString("IHDR")
	chunk.Write(payload)
	sum := crc32.ChecksumIEEE(chunk.Bytes()[4:])
	binary.BigEndian.PutUint32(n[:], sum)
	chunk.Write(n[:])
	out := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	return append(out, chunk.Bytes()...)
}
