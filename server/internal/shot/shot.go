// Package shot macht aus einer Webseite die beiden Fassungen für den Bildschirm.
//
// Ein unsichtbarer Browser öffnet die Seite in der Größe der Fassung und
// speichert das sichtbare Fenster. Quer und hochkant entstehen nacheinander,
// damit eine Seite mit eigener Hochkant-Ansicht beide Bilder füllen kann.
package shot

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"screeno/server/internal/domain"
)

const (
	// DefaultWait ist die Pause nach dem Laden, bevor das Bild entsteht.
	DefaultWait = 2 * time.Second
	// DefaultTimeout bricht einen hängenden Abruf ab.
	DefaultTimeout = 30 * time.Second
	reflowWait     = 300 * time.Millisecond
)

var (
	// ErrURL meint eine Adresse, die keine http- oder https-Seite ist.
	ErrURL = errors.New("shot: url")
	// ErrBrowser meint, dass kein Chrome, Chromium oder Edge gefunden wurde.
	ErrBrowser = errors.New("shot: browser")
)

// Options steuert Größe, Wartezeit und den Browser.
type Options struct {
	Browser         string
	Wait            time.Duration
	Timeout         time.Duration
	LandscapeWidth  int
	LandscapeHeight int
	PortraitWidth   int
	PortraitHeight  int
}

// Result sind die beiden PNG-Fassungen.
type Result struct {
	Landscape []byte
	Portrait  []byte
}

func (o Options) withDefaults() Options {
	if o.Wait <= 0 {
		o.Wait = DefaultWait
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.LandscapeWidth < 1 {
		o.LandscapeWidth = domain.LandscapeWidth
	}
	if o.LandscapeHeight < 1 {
		o.LandscapeHeight = domain.LandscapeHeight
	}
	if o.PortraitWidth < 1 {
		o.PortraitWidth = domain.PortraitWidth
	}
	if o.PortraitHeight < 1 {
		o.PortraitHeight = domain.PortraitHeight
	}
	return o
}

// ParseURL nimmt eine http- oder https-Adresse. Fehlt das Schema, gilt https.
func ParseURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ErrURL
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, ErrURL
	}
	return u, nil
}

// FindBrowser liefert den Pfad zu Chrome, Chromium oder Edge.
// SCREEN_BROWSER geht vor, danach die üblichen Namen und Installationsorte.
func FindBrowser() (string, error) {
	if p := strings.TrimSpace(os.Getenv("SCREEN_BROWSER")); p != "" {
		if fileExists(p) {
			return p, nil
		}
		return "", fmt.Errorf("%w: %s", ErrBrowser, p)
	}
	for _, name := range []string{"msedge", "chrome", "google-chrome", "chromium", "chromium-browser", "msedge.exe", "chrome.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	for _, p := range browserCandidates() {
		if fileExists(p) {
			return p, nil
		}
	}
	return "", ErrBrowser
}

func browserCandidates() []string {
	switch runtime.GOOS {
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		return []string{
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			filepath.Join(local, `Google\Chrome\Application\chrome.exe`),
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			filepath.Join(local, `Microsoft\Edge\Application\msedge.exe`),
		}
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	default:
		return []string{
			"/usr/bin/google-chrome",
			"/usr/bin/google-chrome-stable",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/microsoft-edge",
		}
	}
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// Capture lädt die Seite und liefert Quer- und Hochkantfassung als PNG.
func Capture(ctx context.Context, pageURL string, opt Options) (Result, error) {
	u, err := ParseURL(pageURL)
	if err != nil {
		return Result{}, err
	}
	opt = opt.withDefaults()
	browser := opt.Browser
	if browser == "" {
		browser, err = FindBrowser()
		if err != nil {
			return Result{}, err
		}
	} else if !fileExists(browser) {
		return Result{}, fmt.Errorf("%w: %s", ErrBrowser, browser)
	}

	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opt.Timeout)
		defer cancel()
	}

	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts,
		chromedp.ExecPath(browser),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("hide-scrollbars", true),
		chromedp.Flag("mute-audio", true),
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer cancelAlloc()
	taskCtx, cancelTask := chromedp.NewContext(allocCtx)
	defer cancelTask()

	if err := chromedp.Do(taskCtx,
		installHideConsent,
		chromedp.EmulateViewport(int64(opt.LandscapeWidth), int64(opt.LandscapeHeight)),
		chromedp.Navigate(u.String()),
		chromedp.WaitReady("body"),
		hideConsent,
		chromedp.Sleep(opt.Wait),
		hideConsent,
	); err != nil {
		return Result{}, err
	}
	land, err := chromedp.Run(taskCtx, chromedp.CaptureScreenshot())
	if err != nil {
		return Result{}, err
	}
	if err := chromedp.Do(taskCtx,
		chromedp.EmulateViewport(int64(opt.PortraitWidth), int64(opt.PortraitHeight)),
		chromedp.Sleep(reflowWait),
		hideConsent,
	); err != nil {
		return Result{}, err
	}
	port, err := chromedp.Run(taskCtx, chromedp.CaptureScreenshot())
	if err != nil {
		return Result{}, err
	}
	if len(land) == 0 || len(port) == 0 {
		return Result{}, errors.New("shot: empty")
	}
	return Result{Landscape: land, Portrait: port}, nil
}

var installHideConsent = chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
	if _, err := cdp.Call(ctx, t, page.Enable, page.EnableParams{}); err != nil {
		return err
	}
	_, err := cdp.Call(ctx, t, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: hideConsentJS,
	})
	return err
})

var hideConsent = chromedp.Evaluate[chromedp.Void](hideConsentJS)

// Stem ist der Dateiname ohne Endung, aus Host und Pfad der Adresse.
func Stem(u *url.URL) string {
	if u == nil {
		return "seite"
	}
	host := u.Hostname()
	if host == "" {
		host = "seite"
	}
	path := strings.Trim(u.EscapedPath(), "/")
	base := host
	if path != "" {
		base += "-" + path
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "seite"
	}
	if len(out) > 80 {
		out = strings.Trim(out[:80], "-.")
	}
	return out
}

// Write speichert die Fassungen als name-quer.png und name-hoch.png.
func Write(dir, name string, res Result) (landscapePath, portraitPath string, err error) {
	if dir == "" {
		dir = "."
	}
	if name == "" {
		name = "seite"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	landscapePath = filepath.Join(dir, name+"-quer.png")
	portraitPath = filepath.Join(dir, name+"-hoch.png")
	if err := os.WriteFile(landscapePath, res.Landscape, 0o644); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(portraitPath, res.Portrait, 0o644); err != nil {
		return "", "", err
	}
	return landscapePath, portraitPath, nil
}
