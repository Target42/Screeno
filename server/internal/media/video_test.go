package media

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestParseProbe(t *testing.T) {
	raw := []byte(`{
		"streams": [{
			"width": 1920,
			"height": 1080,
			"duration": "2.400000",
			"tags": {"rotate": "90"},
			"side_data_list": [{"rotation": -90}]
		}],
		"format": {"duration": "2.400000"}
	}`)
	info, err := parseProbe(raw)
	if err != nil {
		t.Fatal(err)
	}
	if info.Width != 1080 || info.Height != 1920 || durationMs(info.Duration) != 2400 {
		t.Fatalf("%+v", info)
	}
	if _, err := parseProbe([]byte(`{"streams":[]}`)); err == nil {
		t.Fatal("empty stream accepted")
	}
}

func TestFitPlayback(t *testing.T) {
	if w, h := fitPlayback(1920, 1080); w != 1920 || h != 1080 {
		t.Fatalf("1080p %d×%d", w, h)
	}
	if w, h := fitPlayback(1280, 720); w != 1280 || h != 720 {
		t.Fatalf("720p %d×%d", w, h)
	}
	if w, h := fitPlayback(3440, 1440); w != 1920 || h != 804 {
		t.Fatalf("ultrawide %d×%d", w, h)
	}
	if w, h := fitPlayback(1440, 3440); w != 804 || h != 1920 {
		t.Fatalf("portrait %d×%d", w, h)
	}
	if w, h := fitPlayback(1919, 1080); w != 1918 || h != 1080 {
		t.Fatalf("ungerade %d×%d", w, h)
	}
}

func TestIsMP4AndEven(t *testing.T) {
	if IsMP4([]byte("not a video")) || !IsMP4([]byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}) {
		t.Fatal("ftyp")
	}
	if even(1080) != 1080 || even(1919) != 1918 || even(1) != 2 {
		t.Fatal("even")
	}
	if !turned(90) || !turned(-90) || turned(180) {
		t.Fatal("rotate")
	}
}

func TestConvertVideoRejectsWithoutTool(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		if _, err := exec.LookPath("ffprobe"); err == nil {
			t.Skip("ffmpeg ist installiert")
		}
	}
	_, err := ConvertVideo(context.Background(), []byte{0, 0, 0, 18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, 64, 36, 36, 64)
	if !errors.Is(err, ErrTool) && !errors.Is(err, ErrConvert) && !errors.Is(err, ErrFormat) {
		t.Fatalf("%v", err)
	}
}

func TestConvertVideoLetterbox(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg fehlt")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=red:s=160x90:d=0.4",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-an", src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("quelle: %v %s", err, out)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ConvertVideo(context.Background(), data, 128, 72, 72, 128)
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != "mp4" || res.Portrait != nil || res.DurationMs < 300 || res.DurationMs > 600 {
		t.Fatalf("%s %dms portrait %v", res.Format, res.DurationMs, res.Portrait != nil)
	}
	if res.SourceWidth != 160 || res.SourceHeight != 90 {
		t.Fatalf("quelle %dx%d", res.SourceWidth, res.SourceHeight)
	}
}
