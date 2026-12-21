package display

import "testing"

func TestLetterboxPortraitOnLandscape(t *testing.T) {
	spot := Letterbox(1080, 1920, 1920, 1080)
	if spot.H != 1080 || spot.W >= 1920 || spot.X < MinBar {
		t.Fatalf("spot %+v", spot)
	}
}

func TestFullHDHasNoBars(t *testing.T) {
	spot := Letterbox(1920, 1080, 1920, 1080)
	if spot != (Rect{W: 1920, H: 1080}) {
		t.Fatalf("spot %+v", spot)
	}
	bars := FreeBars(spot, 1920, 1080)
	if bars != (Bars{}) || bars.Usable() {
		t.Fatalf("bars %+v", bars)
	}
}

func TestUltrawideSideBars(t *testing.T) {
	content := ContentOnScreen(3440, 1440, 1920, 1080, 3440, 1440, false)
	bars := FreeBars(content, 3440, 1440)
	if content.W != 2560 || content.H != 1440 {
		t.Fatalf("content %+v", content)
	}
	if bars.Side() != 440 || bars.Cap() != 0 || !bars.Usable() {
		t.Fatalf("bars %+v", bars)
	}
}

func TestStretchedFullHDHasNoBars(t *testing.T) {
	content := ContentOnScreen(1920, 1080, 1920, 1080, 3440, 1440, false)
	bars := FreeBars(content, 3440, 1440)
	if bars != (Bars{}) {
		t.Fatalf("content %+v bars %+v", content, bars)
	}
}

func TestContainLeavesTopAndBottom(t *testing.T) {
	content := ContentOnScreen(1920, 1080, 1920, 1080, 1080, 1920, true)
	bars := FreeBars(content, 1080, 1920)
	if bars.Side() != 0 || bars.Cap() < MinBar || !bars.Usable() {
		t.Fatalf("content %+v bars %+v", content, bars)
	}
}

func TestViewerSwapsWhenTurned(t *testing.T) {
	w, h := ViewerSize(3440, 1440, 90)
	if w != 1440 || h != 3440 {
		t.Fatalf("%d×%d", w, h)
	}
	w, h = ViewerSize(3440, 1440, 0)
	if w != 3440 || h != 1440 {
		t.Fatalf("%d×%d", w, h)
	}
	w, h = ViewerSize(3440, 1440, 180)
	if w != 3440 || h != 1440 {
		t.Fatalf("180: %d×%d", w, h)
	}
}
