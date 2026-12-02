package display

import (
	"errors"
	"testing"
)

func TestNormalize(t *testing.T) {
	orient, edge, rot, err := Normalize(Landscape, "")
	if err != nil || orient != Landscape || edge != "" || rot != 0 {
		t.Fatalf("%s %s %d %v", orient, edge, rot, err)
	}
	if _, _, _, err := Normalize(Landscape, EdgeLeft); !errors.Is(err, ErrEdge) {
		t.Fatalf("landscape edge: %v", err)
	}
	if _, _, _, err := Normalize(Portrait, ""); !errors.Is(err, ErrEdge) {
		t.Fatalf("portrait without edge: %v", err)
	}
	_, _, rot, err = Normalize(Portrait, EdgeLeft)
	if err != nil || rot != 90 {
		t.Fatalf("left %d %v", rot, err)
	}
	_, _, rot, err = Normalize(Portrait, EdgeRight)
	if err != nil || rot != 270 {
		t.Fatalf("right %d %v", rot, err)
	}
	if _, _, _, err := Normalize("hoch", ""); !errors.Is(err, ErrOrientation) {
		t.Fatalf("bad: %v", err)
	}
}

func TestRendition(t *testing.T) {
	if v, f := Rendition(Landscape, true); v != Landscape || f != FitExact {
		t.Fatalf("landscape %s %s", v, f)
	}
	if v, f := Rendition(Portrait, true); v != Portrait || f != FitExact {
		t.Fatalf("portrait %s %s", v, f)
	}
	if v, f := Rendition(Portrait, false); v != Landscape || f != FitContain {
		t.Fatalf("fallback %s %s", v, f)
	}
}
