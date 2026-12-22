package shot

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseURL(t *testing.T) {
	u, err := ParseURL("example.com/plan")
	if err != nil {
		t.Fatal(err)
	}
	if u.String() != "https://example.com/plan" {
		t.Fatalf("schema %s", u)
	}
	u, err = ParseURL("http://127.0.0.1:8090/")
	if err != nil || u.Scheme != "http" {
		t.Fatalf("http %v %v", u, err)
	}
	for _, raw := range []string{"", "ftp://example.com", "javascript:alert(1)", "https://"} {
		if _, err := ParseURL(raw); err == nil {
			t.Fatalf("angenommen: %s", raw)
		}
	}
}

func TestStem(t *testing.T) {
	u, err := ParseURL("https://Cafe.Example/mittag/karte")
	if err != nil {
		t.Fatal(err)
	}
	if got := Stem(u); got != "Cafe.Example-mittag-karte" {
		t.Fatalf("stem %s", got)
	}
}

func TestCaptureHidesCookieBanner(t *testing.T) {
	if _, err := FindBrowser(); err != nil {
		t.Skip(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><style>
html,body{margin:0;height:100%;background:#1b4d3e}
#banner{position:fixed;inset:0;background:#c0c;color:#fff;display:flex;align-items:center;justify-content:center;font:28px sans-serif}
</style></head><body>
<div id="cookie-banner"><div id="banner">Wir verwenden Cookies<button>Alle akzeptieren</button></div></div>
<script>
setTimeout(function(){
  var late = document.createElement("div");
  late.id = "onetrust-banner-sdk";
  late.style.cssText = "position:fixed;left:0;right:0;bottom:0;height:80px;background:#fc0;z-index:9999";
  late.textContent = "OneTrust";
  document.body.appendChild(late);
}, 250);
</script>
</body></html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	res, err := Capture(ctx, srv.URL, Options{
		Wait:            600 * time.Millisecond,
		Timeout:         45 * time.Second,
		LandscapeWidth:  320,
		LandscapeHeight: 180,
		PortraitWidth:   180,
		PortraitHeight:  320,
	})
	if err != nil {
		t.Fatal(err)
	}
	land := mustPNG(t, res.Landscape)
	assertNear(t, land.At(160, 90), 27, 77, 62)
	assertNear(t, land.At(160, 170), 27, 77, 62)
}

func TestCaptureLocalPage(t *testing.T) {
	if _, err := FindBrowser(); err != nil {
		t.Skip(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><style>
html,body{margin:0;height:100%;background:#c00}
@media (orientation:portrait){html,body{background:#00c}}
</style></head><body></body></html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	res, err := Capture(ctx, srv.URL, Options{
		Wait:            200 * time.Millisecond,
		Timeout:         45 * time.Second,
		LandscapeWidth:  320,
		LandscapeHeight: 180,
		PortraitWidth:   180,
		PortraitHeight:  320,
	})
	if err != nil {
		t.Fatal(err)
	}
	land := mustPNG(t, res.Landscape)
	port := mustPNG(t, res.Portrait)
	if land.Bounds().Dx() != 320 || land.Bounds().Dy() != 180 {
		t.Fatalf("quer %v", land.Bounds())
	}
	if port.Bounds().Dx() != 180 || port.Bounds().Dy() != 320 {
		t.Fatalf("hoch %v", port.Bounds())
	}
	assertNear(t, land.At(160, 90), 200, 0, 0)
	assertNear(t, port.At(90, 160), 0, 0, 200)

	dir := t.TempDir()
	landPath, portPath, err := Write(dir, "probe", res)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(landPath) != "probe-quer.png" || filepath.Base(portPath) != "probe-hoch.png" {
		t.Fatalf("namen %s %s", landPath, portPath)
	}
	if _, err := os.Stat(landPath); err != nil {
		t.Fatal(err)
	}
}

func mustPNG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func assertNear(t *testing.T, c interface{ RGBA() (r, g, b, a uint32) }, r, g, b uint32) {
	t.Helper()
	pr, pg, pb, _ := c.RGBA()
	pr, pg, pb = pr>>8, pg>>8, pb>>8
	if abs(pr, r) > 20 || abs(pg, g) > 20 || abs(pb, b) > 20 {
		t.Fatalf("pixel %d %d %d, erwartet %d %d %d", pr, pg, pb, r, g, b)
	}
}

func abs(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}
