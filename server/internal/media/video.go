// Video wird auf dem Server zur Fassung. Der Pi spielt MP4 mit H.264, stumm.
// Die Länge der Datei ist die Spieldauer, länger als die maximale Spotlänge
// wird abgelehnt. ffmpeg und ffprobe müssen auf dem Server liegen.

package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"screeno/server/internal/domain"
)

const transcodeTimeout = 2 * time.Minute

// ErrTooLong meint ein Video über der maximalen Spotlänge.
var ErrTooLong = errors.New("media: duration")

// ErrTool meint, dass ffmpeg oder ffprobe fehlt.
var ErrTool = errors.New("media: tool")

// IsMP4 erkennt eine ISO-BMFF-Datei am ftyp-Kasten.
func IsMP4(b []byte) bool {
	return len(b) >= 12 && bytes.Equal(b[4:8], []byte("ftyp"))
}

// ConvertVideo prüft die Datei und schreibt die stumme H.264-Fassung.
func ConvertVideo(ctx context.Context, data []byte, landW, landH, portW, portH int) (Result, error) {
	if landW < 2 || landH < 2 || portW < 2 || portH < 2 ||
		landW > domain.MaxRenditionEdge || landH > domain.MaxRenditionEdge ||
		portW > domain.MaxRenditionEdge || portH > domain.MaxRenditionEdge {
		return Result{}, ErrConvert
	}
	if len(data) == 0 || len(data) > domain.MaxVideoBytes {
		return Result{}, ErrTooLarge
	}
	if !IsMP4(data) {
		return Result{}, ErrFormat
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return Result{}, ErrTool
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return Result{}, ErrTool
	}

	dir, err := os.MkdirTemp("", "screeno-video-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	in := dir + "/in.mp4"
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return Result{}, err
	}
	info, err := probe(ctx, in)
	if err != nil {
		return Result{}, err
	}
	if info.Duration > float64(domain.MaxSpotSeconds)+0.05 {
		return Result{}, ErrTooLong
	}
	if info.Duration < 0.1 || info.Width < 1 || info.Height < 1 {
		return Result{}, ErrConvert
	}
	if info.Width > domain.MaxImageEdge || info.Height > domain.MaxImageEdge {
		return Result{}, ErrEdge
	}

	landW, landH = fitPlayback(landW, landH)
	landscape, err := render(ctx, dir, in, "landscape.mp4", landW, landH)
	if err != nil {
		return Result{}, err
	}
	out, err := probe(ctx, dir+"/landscape.mp4")
	if err != nil {
		return Result{}, err
	}
	ms := durationMs(out.Duration)
	if ms < 1 {
		return Result{}, ErrConvert
	}
	res := Result{
		Format:       "mp4",
		SourceWidth:  info.Width,
		SourceHeight: info.Height,
		Landscape:    landscape,
		DurationMs:   ms,
	}
	if info.Height > info.Width {
		portW, portH = fitPlayback(portW, portH)
		portrait, err := render(ctx, dir, in, "portrait.mp4", portW, portH)
		if err != nil {
			return Result{}, err
		}
		res.Portrait = portrait
	}
	return res, nil
}

type probeInfo struct {
	Width    int
	Height   int
	Duration float64
}

// FileSize nennt Breite und Höhe der gespeicherten Fassung.
func FileSize(ctx context.Context, path string) (int, int, error) {
	info, err := probe(ctx, path)
	if err != nil {
		return 0, 0, err
	}
	return info.Width, info.Height, nil
}

func probe(ctx context.Context, path string) (probeInfo, error) {
	out, err := run(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height,duration:stream_tags=rotate:stream_side_data=rotation:format=duration",
		"-of", "json",
		path,
	)
	if err != nil {
		return probeInfo{}, err
	}
	info, err := parseProbe(out)
	if err != nil {
		slog.Warn("video", "probe", trim(out))
		return probeInfo{}, ErrConvert
	}
	return info, nil
}

func parseProbe(raw []byte) (probeInfo, error) {
	var body struct {
		Streams []struct {
			Width    int    `json:"width"`
			Height   int    `json:"height"`
			Duration string `json:"duration"`
			Tags     struct {
				Rotate string `json:"rotate"`
			} `json:"tags"`
			Side []struct {
				Rotation float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return probeInfo{}, err
	}
	if len(body.Streams) == 0 || body.Streams[0].Width < 1 || body.Streams[0].Height < 1 {
		return probeInfo{}, errors.New("kein bildstrom")
	}
	stream := body.Streams[0]
	rotate := 0
	if len(stream.Side) > 0 {
		rotate = int(stream.Side[0].Rotation)
	} else if stream.Tags.Rotate != "" {
		rotate, _ = strconv.Atoi(strings.TrimSpace(stream.Tags.Rotate))
	}
	w, h := stream.Width, stream.Height
	if turned(rotate) {
		w, h = h, w
	}
	duration := stream.Duration
	if duration == "" {
		duration = body.Format.Duration
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(duration), 64)
	if err != nil || seconds <= 0 {
		return probeInfo{}, errors.New("dauer fehlt")
	}
	return probeInfo{Width: w, Height: h, Duration: seconds}, nil
}

func render(ctx context.Context, dir, in, name string, w, h int) ([]byte, error) {
	out := dir + "/" + name
	vf := fmt.Sprintf(
		"scale=%d:%d:force_original_aspect_ratio=decrease:flags=lanczos,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,setsar=1",
		w, h, w, h,
	)
	if _, err := run(ctx, "ffmpeg",
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", in,
		"-an",
		"-vf", vf,
		"-c:v", "libx264",
		"-profile:v", "high",
		"-level", "4.1",
		"-pix_fmt", "yuv420p",
		"-preset", "veryfast",
		"-crf", "20",
		"-maxrate", "6M",
		"-bufsize", "12M",
		"-g", "30",
		"-movflags", "+faststart",
		out,
	); err != nil {
		return nil, err
	}
	buf, err := os.ReadFile(out)
	if err != nil || len(buf) == 0 {
		return nil, ErrConvert
	}
	return buf, nil
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, transcodeTimeout)
	defer cancel()
	if name == "ffmpeg" {
		args = append([]string{"-nostdin"}, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(nil)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, ErrTool
	}
	if err != nil {
		detail := trim(stderr.Bytes())
		slog.Warn("video", "cmd", name, "err", err, "detail", detail)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ErrConvert
		}
		return nil, ErrConvert
	}
	return stdout.Bytes(), nil
}

func durationMs(seconds float64) int {
	ms := int(seconds*1000 + 0.5)
	if ms < 1 {
		return 0
	}
	if ms > domain.MaxSpotSeconds*1000 {
		return domain.MaxSpotSeconds * 1000
	}
	return ms
}

// fitPlayback hält die Fassung im Bereich, den der Player flüssig abspielt.
// Quer bis 1920×1080, das decodiert der Pi 4 in Hardware. Hochkant bis
// 1080×1920, das läuft über den Prozessor. Das Seitenverhältnis bleibt,
// der Player vergrößert auf den Bildschirm. H.264 4:2:0 braucht gerade Kanten.
func fitPlayback(w, h int) (int, int) {
	maxW, maxH := 1920, 1080
	if h > w {
		maxW, maxH = 1080, 1920
	}
	if w < 2 {
		w = 2
	}
	if h < 2 {
		h = 2
	}
	if w <= maxW && h <= maxH {
		return even(w), even(h)
	}
	nw, nh := maxW, (h*maxW+w/2)/w
	if nh > maxH || nw > maxW {
		nh = maxH
		nw = (w*maxH + h/2) / h
	}
	if nw > maxW {
		nw = maxW
	}
	if nh > maxH {
		nh = maxH
	}
	return even(nw), even(nh)
}

func even(n int) int {
	if n < 2 {
		return 2
	}
	if n%2 == 1 {
		return n - 1
	}
	return n
}

func turned(rotate int) bool {
	r := rotate % 360
	if r < 0 {
		r += 360
	}
	return r == 90 || r == 270
}

func trim(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 240 {
		return s[:240]
	}
	return s
}
