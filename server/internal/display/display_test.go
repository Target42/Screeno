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
	orient, edge, rot, err = Normalize(Landscape, EdgeTop)
	if err != nil || orient != Landscape || edge != EdgeTop || rot != 180 {
		t.Fatalf("top %s %s %d %v", orient, edge, rot, err)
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

func TestFrames(t *testing.T) {
	lw, lh, pw, ph := Frames(nil)
	if lw != 1920 || lh != 1080 || pw != 1080 || ph != 1920 {
		t.Fatalf("default %d×%d %d×%d", lw, lh, pw, ph)
	}

	lw, lh, pw, ph = Frames([]Panel{{Width: 1280, Height: 720, Orientation: Landscape}})
	if lw != 1280 || lh != 720 || pw != 720 || ph != 1280 {
		t.Fatalf("one screen %d×%d %d×%d", lw, lh, pw, ph)
	}

	lw, lh, pw, ph = Frames([]Panel{
		{Width: 800, Height: 480, Orientation: Landscape},
		{Width: 1920, Height: 1080, Orientation: Landscape},
	})
	if lw != 1920 || lh != 1080 || pw != 1080 || ph != 1920 {
		t.Fatalf("largest %d×%d %d×%d", lw, lh, pw, ph)
	}

	lw, lh, pw, ph = Frames([]Panel{{
		Width: 1920, Height: 1080, Orientation: Portrait, BottomEdge: EdgeLeft,
	}})
	if lw != 1920 || lh != 1080 || pw != 1080 || ph != 1920 {
		t.Fatalf("turned panel %d×%d %d×%d", lw, lh, pw, ph)
	}

	lw, lh, pw, ph = Frames([]Panel{{
		Width: 1920, Height: 1080, Orientation: Landscape, BottomEdge: EdgeTop,
	}})
	if lw != 1920 || lh != 1080 || pw != 1080 || ph != 1920 {
		t.Fatalf("upside down %d×%d %d×%d", lw, lh, pw, ph)
	}

	lw, lh, pw, ph = Frames([]Panel{{Width: 8000, Height: 2000, Orientation: Landscape}})
	if lw != 4096 || lh != 1024 || pw != 1024 || ph != 4096 {
		t.Fatalf("capped %d×%d %d×%d", lw, lh, pw, ph)
	}

	lw, lh, _, _ = Frames([]Panel{{Width: 0, Height: 0, Orientation: Landscape}})
	if lw != 1920 || lh != 1080 {
		t.Fatalf("unreported %d×%d", lw, lh)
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
