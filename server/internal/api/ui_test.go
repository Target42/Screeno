package api_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"screeno/server/internal/domain"
)

func TestBootstrapAdminSkipsSetup(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	created, err := srv.BootstrapAdmin(context.Background(), "admin@example.de", "admin-passwort", "Plattform")
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("want created")
	}
	created, err = srv.BootstrapAdmin(context.Background(), "admin@example.de", "admin-passwort", "Plattform")
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("second call created again")
	}

	b := newBrowser(t, ts.URL)
	body := b.get("/", http.StatusOK)
	if strings.Contains(body, "Administrator anlegen") || !strings.Contains(body, ">Anmelden<") {
		t.Fatalf("setup still open: %s", body)
	}
	_, home := b.submit("/anmelden", body, map[string]string{
		"email":    "admin@example.de",
		"password": "admin-passwort",
	}, http.StatusOK)
	if !strings.Contains(home, "Kundenkonto anlegen") {
		t.Fatalf("home: %s", home)
	}
}

func TestBrowserAdminCustomersAndPairing(t *testing.T) {
	t.Parallel()
	ts := start(t)

	resp, err := http.PostForm(ts.URL+"/einrichten", url.Values{
		"name":     {"X"},
		"email":    {"x@example.de"},
		"password": {"admin-passwort"},
		"csrf":     {"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("csrf status %d", resp.StatusCode)
	}

	user := newUser(t, ts.URL)
	var early accountBody
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email":    "frueh@example.de",
		"password": "frueh-passwort",
		"name":     "Frühstück",
	}, &early, http.StatusCreated)
	var me map[string]any
	user.json(http.MethodGet, "/v1/me", nil, &me, http.StatusOK)
	if me["role"] != "customer" {
		t.Fatalf("role %+v", me)
	}

	b := newBrowser(t, ts.URL)
	setup := b.get("/", http.StatusOK)
	if !strings.Contains(setup, "Administrator anlegen") {
		t.Fatalf("setup: %s", setup)
	}
	_, home := b.submit("/einrichten", setup, map[string]string{
		"name":     "Plattform",
		"email":    "leitung@example.de",
		"password": "admin-passwort",
	}, http.StatusOK)
	if !strings.Contains(home, "Frühstück") || !strings.Contains(home, "Kundenkonto anlegen") {
		t.Fatalf("customers: %s", home)
	}

	outsider := newUser(t, ts.URL)
	var later accountBody
	outsider.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email":    "spaeter@example.de",
		"password": "spaeter-passwort",
		"name":     "Später",
	}, &later, http.StatusCreated)
	if later.Name != "Später" || later.Title != "Später" {
		t.Fatalf("register %+v", later)
	}
	var laterMe map[string]any
	outsider.json(http.MethodGet, "/v1/me", nil, &laterMe, http.StatusOK)
	if laterMe["role"] != "customer" {
		t.Fatalf("later me %+v", laterMe)
	}

	adminClient := newUser(t, ts.URL)
	var session map[string]any
	adminClient.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email":    "leitung@example.de",
		"password": "admin-passwort",
	}, &session, http.StatusOK)
	if session["role"] != "admin" || session["name"] != "Plattform" {
		t.Fatalf("session %+v", session)
	}
	var pairDenied map[string]string
	adminClient.json(http.MethodPost, "/v1/pairings", map[string]string{"code": "123456"}, &pairDenied, http.StatusForbidden)
	if pairDenied["error"] != "Geräte werden einem Kundenkonto zugeordnet" {
		t.Fatalf("pair %+v", pairDenied)
	}

	_, taken := b.submit("/kunden", home, map[string]string{
		"name":     "Frühstück",
		"email":    "frueh@example.de",
		"password": "frueh-passwort",
	}, http.StatusConflict)
	if !strings.Contains(taken, "E-Mail ist bereits registriert") || !strings.Contains(taken, `value="frueh@example.de"`) {
		t.Fatalf("taken: %s", taken)
	}

	const cafe = "Café & Co <Nord>"
	loc, page := b.submit("/kunden", taken, map[string]string{
		"name":     cafe,
		"email":    "nord@example.de",
		"password": "kunden-passwort",
	}, http.StatusOK)
	customerPath := strings.TrimSuffix(loc.Path, "/geraete")
	if len(strings.TrimPrefix(customerPath, "/kunden/")) != 32 {
		t.Fatalf("path %s", loc)
	}
	if !strings.Contains(page, "Café &amp; Co &lt;Nord&gt;") || !strings.Contains(page, "Kundenkonto ist angelegt") {
		t.Fatalf("created: %s", page)
	}
	if !strings.Contains(page, "Noch kein Gerät") || !strings.Contains(page, "Noch keine Adresse") || !strings.Contains(page, `id="place-konto"`) {
		t.Fatalf("devices: %s", page)
	}

	_, bad := b.submit(customerPath+"/koppeln", page, map[string]string{"code": "12"}, http.StatusBadRequest)
	if !strings.Contains(bad, "sechs Ziffern") {
		t.Fatalf("bad code: %s", bad)
	}

	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &hello, http.StatusOK)
	if len(hello.PairingCode) != 6 {
		t.Fatalf("code %q", hello.PairingCode)
	}
	pairedURL, paired := b.submit(customerPath+"/koppeln", bad, map[string]string{"code": hello.PairingCode}, http.StatusOK)
	if pairedURL.Path != customerPath+"/geraete" || !strings.Contains(pairedURL.RawQuery, "hinweis=gekoppelt") {
		t.Fatalf("redirect %s", pairedURL)
	}
	for _, want := range []string{id, "Gerät ist gekoppelt", "gerade erreichbar", "quer", domain.DefaultGroupName} {
		if !strings.Contains(paired, want) {
			t.Fatalf("missing %q in %s", want, paired)
		}
	}

	_, _ = b.submit("/abmelden", paired, nil, http.StatusOK)
	login := b.get("/anmelden", http.StatusOK)
	if strings.Contains(login, "Administrator anlegen") || strings.Contains(login, "Kundenkonto anlegen") || strings.Contains(login, `action="/registrieren"`) || !strings.Contains(login, ">Anmelden<") || !strings.Contains(login, `href="/registrieren"`) {
		t.Fatalf("login: %s", login)
	}
	_, wrong := b.submit("/anmelden", login, map[string]string{
		"email":    "nord@example.de",
		"password": "falsch-falsch",
	}, http.StatusUnauthorized)
	if !strings.Contains(wrong, "E-Mail oder Passwort ist falsch") || !strings.Contains(wrong, `value="nord@example.de"`) {
		t.Fatalf("wrong: %s", wrong)
	}
	_, own := b.submit("/anmelden", wrong, map[string]string{
		"email":    "nord@example.de",
		"password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.Contains(own, id) || !strings.Contains(own, "Gerät koppeln") || strings.Contains(own, "Kundenkonto anlegen") || strings.Contains(own, "Noch kein Bild") {
		t.Fatalf("customer home: %s", own)
	}

	client := *b.http
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	red, err := client.Get(ts.URL + customerPath)
	if err != nil {
		t.Fatal(err)
	}
	defer red.Body.Close()
	_, _ = io.Copy(io.Discard, red.Body)
	if red.StatusCode != http.StatusSeeOther {
		t.Fatalf("own customer page %d", red.StatusCode)
	}
	locURL, err := red.Location()
	if err != nil {
		t.Fatal(err)
	}
	if locURL.Path != "/geraete" {
		t.Fatalf("location %s", locURL)
	}

	missing := b.get("/kunden/"+strings.Repeat("0", 32), http.StatusNotFound)
	if !strings.Contains(missing, "Kunde nicht gefunden") {
		t.Fatalf("missing: %s", missing)
	}
	_, denied := b.submit("/kunden", own, map[string]string{
		"name":     "Noch einer",
		"email":    "noch@example.de",
		"password": "noch-passwort",
	}, http.StatusForbidden)
	if !strings.Contains(denied, "Berechtigung") {
		t.Fatalf("denied: %s", denied)
	}
}

func TestBrowserCustomerAds(t *testing.T) {
	t.Parallel()
	ts := start(t)
	b := newBrowser(t, ts.URL)
	setup := b.get("/", http.StatusOK)
	_, home := b.submit("/einrichten", setup, map[string]string{
		"name": "Plattform", "email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	loc, _ := b.submit("/kunden", home, map[string]string{
		"name": "Café Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	base := strings.TrimSuffix(loc.Path, "/geraete")
	page := b.get(base+"/werbung", http.StatusOK)
	if !strings.Contains(page, "Gewerbe und Werbung") || strings.Contains(page, "Eigene Gruppe sperren") {
		t.Fatalf("form: %s", page)
	}

	_, missing := b.submit(base+"/werbung", page, map[string]string{
		"trade": "", "block_mode": "own",
	}, http.StatusBadRequest)
	if !strings.Contains(missing, "Gewerbe fehlt") {
		t.Fatalf("trade: %s", missing)
	}

	savedURL, saved := b.submit(base+"/werbung", missing, map[string]string{
		"trade": "cafe", "block_mode": "own",
	}, http.StatusOK)
	if !strings.Contains(savedURL.RawQuery, "hinweis=werbung") || !strings.Contains(saved, "Gewerbe und Werbung sind gespeichert.") {
		t.Fatalf("redirect %s", savedURL)
	}
	if !strings.Contains(saved, `value="cafe" selected`) || !strings.Contains(saved, "Dieses Gewerbe liegt in der Gruppe Gastronomie.") || !strings.Contains(saved, "Eigene Gruppe, Gastronomie") {
		t.Fatalf("saved: %s", saved)
	}

	_, empty := b.postForm(base+"/werbung", saved, url.Values{
		"trade": {"cafe"}, "block_mode": {"custom"},
	}, http.StatusBadRequest)
	if !strings.Contains(empty, "mindestens eine Gruppe") {
		t.Fatalf("empty groups: %s", empty)
	}

	customURL, custom := b.postForm(base+"/werbung", empty, url.Values{
		"trade":      {"cafe"},
		"block_mode": {"custom"},
		"block":      {"bekleidung", "gastronomie"},
		"want":       {"kultur"},
		"exclude":    {"alkohol"},
	}, http.StatusOK)
	if !strings.Contains(customURL.RawQuery, "hinweis=werbung") {
		t.Fatalf("custom %s", customURL)
	}
	for _, want := range []string{
		`value="custom" checked`,
		`name="block" value="gastronomie" checked`,
		`name="block" value="bekleidung" checked`,
		`name="want" value="kultur" checked`,
		`name="exclude" value="alkohol" checked`,
	} {
		if !strings.Contains(custom, want) {
			t.Fatalf("missing %q in %s", want, custom)
		}
	}
	if strings.Contains(custom, `name="block" value="baeckerei" checked`) {
		t.Fatalf("bakery blocked: %s", custom)
	}

	_, both := b.postForm(base+"/werbung", custom, url.Values{
		"trade": {"cafe"}, "block_mode": {"own"}, "want": {"alkohol"}, "exclude": {"alkohol"},
	}, http.StatusBadRequest)
	if !strings.Contains(both, "zugleich erwünscht und ausgeschlossen: Alkohol") {
		t.Fatalf("both: %s", both)
	}

	_, login := b.submit("/abmelden", both, nil, http.StatusOK)
	_, _ = b.submit("/anmelden", login, map[string]string{
		"email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	own := b.get("/werbung", http.StatusOK)
	if !strings.Contains(own, `action="/werbung"`) || !strings.Contains(own, `value="cafe" selected`) {
		t.Fatalf("customer: %s", own)
	}
	_, denied := b.submit(base+"/werbung", own, map[string]string{
		"trade": "baeckerei", "block_mode": "none",
	}, http.StatusForbidden)
	if !strings.Contains(denied, "Berechtigung") {
		t.Fatalf("customer admin route: %s", denied)
	}
	_, kept := b.submit("/werbung", own, map[string]string{
		"trade": "pension", "block_mode": "none",
	}, http.StatusOK)
	if !strings.Contains(kept, `value="pension" selected`) || !strings.Contains(kept, `value="none" checked`) || !strings.Contains(kept, "Unterkunft") {
		t.Fatalf("own save: %s", kept)
	}
}

func TestBrowserUploadsImageIntoLoop(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}
	b := newBrowser(t, ts.URL)
	login := b.get("/", http.StatusOK)
	_, home := b.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	loc, _ := b.submit("/kunden", home, map[string]string{
		"name": "Café Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	base := strings.TrimSuffix(loc.Path, "/geraete")
	page := b.get(base+"/bilder", http.StatusOK)
	loopPage := b.get(base+"/schleife", http.StatusOK)
	if !strings.Contains(page, "Noch kein Bild") || strings.Contains(page, "Gerät koppeln") || !strings.Contains(page, "Wird hochgeladen") || !strings.Contains(loopPage, "Die Schleife ist leer") || !strings.Contains(loopPage, domain.DefaultGroupName) {
		t.Fatalf("empty library: %s\n%s", page, loopPage)
	}

	_, page = b.submitFile(base+"/medien", page, "spot.png", pngBytes(t, 30, 60), http.StatusOK)
	if !strings.Contains(page, "Bild ist hochgeladen") || !strings.Contains(page, "spot.png") || !strings.Contains(page, "30×60") || !strings.Contains(page, "auch hochkant") {
		t.Fatalf("uploaded: %s", page)
	}
	if strings.Contains(page, "Noch kein Bild") {
		t.Fatalf("empty text remains: %s", page)
	}
	id := mediaID(t, page)

	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "add", "media_id": id, "seconds": "10",
	}, http.StatusOK)
	if !strings.Contains(page, "Schleife ist gespeichert") || !strings.Contains(page, "Entfernen") {
		t.Fatalf("added: %s", page)
	}
	_, tooLong := b.submit(base+"/schleife", page, map[string]string{
		"op": "duration", "index": "0", "seconds": "31",
	}, http.StatusBadRequest)
	if !strings.Contains(tooLong, "30 Sekunden") || !strings.Contains(tooLong, `value="10"`) {
		t.Fatalf("too long: %s", tooLong)
	}
	_, page = b.submit(base+"/schleife", tooLong, map[string]string{
		"op": "duration", "index": "0", "seconds": "12",
	}, http.StatusOK)
	if !strings.Contains(page, `value="12"`) {
		t.Fatalf("duration: %s", page)
	}
	_, rejected := b.submitFile(base+"/medien", page, "bild.gif", []byte("GIF89a not an image"), http.StatusBadRequest)
	if !strings.Contains(rejected, "Nur JPEG, PNG oder MP4") || !strings.Contains(rejected, `id="fault"`) || strings.Count(rejected, `<p class="error">`) != 1 {
		t.Fatalf("gif: %s", rejected)
	}

	imgReq, err := http.NewRequest(http.MethodGet, ts.URL+"/medien/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	imgResp, err := b.http.Do(imgReq)
	if err != nil {
		t.Fatal(err)
	}
	defer imgResp.Body.Close()
	imgBody, err := io.ReadAll(imgResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if imgResp.StatusCode != http.StatusOK || imgResp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("preview %d %s", imgResp.StatusCode, imgResp.Header.Get("Content-Type"))
	}
	if got := decodePNG(t, imgBody).Bounds(); got.Dx() != domain.LandscapeWidth || got.Dy() != domain.LandscapeHeight {
		t.Fatalf("preview bounds %v", got)
	}
	anon, err := http.Get(ts.URL + "/medien/" + id)
	if err != nil {
		t.Fatal(err)
	}
	defer anon.Body.Close()
	_, _ = io.Copy(io.Discard, anon.Body)
	if anon.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anon preview %d", anon.StatusCode)
	}

	_, denied := b.submit("/medien", rejected, nil, http.StatusForbidden)
	if !strings.Contains(denied, "Bilder gehören zu einem Kundenkonto") {
		t.Fatalf("admin upload: %s", denied)
	}

	_, page = b.submitFile(base+"/medien", rejected, "quer.png", pngBytes(t, 60, 30), http.StatusOK)
	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "add", "media_id": mediaID(t, page), "seconds": "8",
	}, http.StatusOK)

	customer := newUser(t, ts.URL)
	customer.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email": "nord@example.de", "password": "kunden-passwort",
	}, nil, http.StatusOK)
	var groups []groupBody
	customer.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	var loop loopBody
	customer.json(http.MethodGet, "/v1/groups/"+groups[0].ID+"/loop", nil, &loop, http.StatusOK)
	if len(loop.Items) != 2 || loop.Items[0].DurationSeconds != 12 || loop.Items[1].DurationSeconds != 8 {
		t.Fatalf("loop %+v", loop.Items)
	}
	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "up", "index": "1",
	}, http.StatusOK)
	customer.json(http.MethodGet, "/v1/groups/"+groups[0].ID+"/loop", nil, &loop, http.StatusOK)
	if len(loop.Items) != 2 || loop.Items[0].DurationSeconds != 8 || loop.Items[1].DurationSeconds != 12 {
		t.Fatalf("moved %+v", loop.Items)
	}

	deviceID, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: deviceID, secret: secret}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": deviceID, "secret": secret}, &hello, http.StatusOK)
	_, paired := b.submit(base+"/koppeln", page, map[string]string{"code": hello.PairingCode}, http.StatusOK)
	var synced struct {
		Loop []struct {
			Duration int    `json:"duration_seconds"`
			URL      string `json:"url"`
		} `json:"loop"`
	}
	dev.json(http.MethodGet, "/v1/sync", nil, &synced, http.StatusOK)
	if len(synced.Loop) != 2 || synced.Loop[0].Duration != 8 || !strings.Contains(synced.Loop[0].URL, loop.Items[0].MediaID) {
		t.Fatalf("sync %+v", synced.Loop)
	}

	_, cleared := b.submit(base+"/schleife", paired, map[string]string{"op": "clear"}, http.StatusOK)
	library := b.get(base+"/bilder", http.StatusOK)
	if !strings.Contains(cleared, "Die Schleife ist leer") || !strings.Contains(library, "spot.png") {
		t.Fatalf("cleared: %s", cleared)
	}
	dev.json(http.MethodGet, "/v1/sync", nil, &synced, http.StatusOK)
	if len(synced.Loop) != 0 {
		t.Fatalf("sync after clear %+v", synced.Loop)
	}

	_, signIn := b.submit("/abmelden", cleared, nil, http.StatusOK)
	_, signed := b.submit("/anmelden", signIn, map[string]string{
		"email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if strings.Contains(signed, "Kundenkonto anlegen") || !strings.Contains(signed, `href="/bilder"`) {
		t.Fatalf("customer home: %s", signed)
	}
	own := b.get("/bilder", http.StatusOK)
	emptyLoop := b.get("/schleife", http.StatusOK)
	if !strings.Contains(own, "spot.png") || !strings.Contains(emptyLoop, "Die Schleife ist leer") {
		t.Fatalf("customer: %s\n%s", own, emptyLoop)
	}
	_, own = b.submitFile("/medien", own, "kunde.png", pngBytes(t, 20, 10), http.StatusOK)
	if !strings.Contains(own, "kunde.png") || !strings.Contains(own, "Bild ist hochgeladen") {
		t.Fatalf("customer upload: %s", own)
	}
	_, batch := b.submitFiles("/medien", own, map[string][]byte{
		"eins.png": pngBytes(t, 20, 10),
		"zwei.png": pngBytes(t, 20, 10),
	}, http.StatusOK)
	if !strings.Contains(batch, "Bilder sind hochgeladen") || !strings.Contains(batch, "eins.png") || !strings.Contains(batch, "zwei.png") {
		t.Fatalf("batch: %s", batch)
	}
}

func TestBrowserPlansWeekdaysWindowsAndPeriods(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}
	b := newBrowser(t, ts.URL)
	login := b.get("/", http.StatusOK)
	_, home := b.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	loc, _ := b.submit("/kunden", home, map[string]string{
		"name": "Café Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	base := strings.TrimSuffix(loc.Path, "/geraete")
	library := b.get(base+"/bilder", http.StatusOK)
	_, library = b.submitFile(base+"/medien", library, "mittag.png", pngBytes(t, 40, 30), http.StatusOK)
	id := mediaID(t, library)
	page := b.get(base+"/schleife", http.StatusOK)
	planPage := b.get(base+"/spielplan", http.StatusOK)
	if !strings.Contains(page, "Die Schleife ist leer") || !strings.Contains(page, `class="picker"`) || !strings.Contains(page, "mittag.png") || strings.Contains(page, "<h2>Wochentage</h2>") {
		t.Fatalf("loop page: %s", page)
	}
	if !strings.Contains(planPage, "Montag") || !strings.Contains(planPage, "Wie Vortag") || strings.Contains(planPage, "Schleife anlegen") {
		t.Fatalf("plan page: %s", planPage)
	}
	planID := hiddenAfter(t, planPage, "<h2>Wochentage</h2>", "plan_id")
	standardID := hiddenValue(t, page, "playlist_id")

	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "playlist", "name": "Mittag",
	}, http.StatusOK)
	if !strings.Contains(page, "<summary>Mittag</summary>") || !detailsOpen(page, "Mittag") {
		t.Fatalf("named loop: %s", page)
	}
	mittagID := hiddenAfter(t, page, "<summary>Mittag</summary>", "playlist_id")
	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "add", "target": "playlist", "playlist_id": mittagID, "media_id": id, "seconds": "9",
	}, http.StatusOK)
	if !strings.Contains(page, "mittag.png") || !strings.Contains(page, `value="9"`) || !detailsOpen(page, "Mittag") {
		t.Fatalf("named loop items: %s", page)
	}
	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "mode", "plan_id": planID, "weekday": "0", "mode": mittagID,
	}, http.StatusOK)
	if !strings.Contains(page, "Montag · Mittag") || !strings.Contains(page, `value="`+mittagID+`" selected`) {
		t.Fatalf("monday: %s", page)
	}
	_, rejected := b.submit(base+"/schleife", page, map[string]string{
		"op": "window", "plan_id": planID, "weekday": "0", "name": "Nacht",
		"start": "22:00", "end": "06:00", "playlist_id": mittagID,
	}, http.StatusBadRequest)
	if !strings.Contains(rejected, "Zeitfenster endet am selben Tag") {
		t.Fatalf("overnight: %s", rejected)
	}
	_, page = b.submit(base+"/schleife", rejected, map[string]string{
		"op": "window", "plan_id": planID, "weekday": "0", "name": "Mittagstisch",
		"start": "11:00", "end": "13:00", "playlist_id": mittagID,
	}, http.StatusOK)
	if !strings.Contains(page, "Mittagstisch, 11:00") || !strings.Contains(page, "13:00") {
		t.Fatalf("window: %s", page)
	}
	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "window", "plan_id": planID, "weekday": "0", "name": "Schluss",
		"start": "22:00", "end": "00:00", "playlist_id": standardID,
	}, http.StatusOK)
	if !strings.Contains(page, "Schluss, 22:00") || !strings.Contains(page, "24:00") {
		t.Fatalf("midnight: %s", page)
	}
	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "mode", "plan_id": planID, "weekday": "1", "mode": "previous",
	}, http.StatusOK)
	if !strings.Contains(page, `value="previous" selected`) {
		t.Fatalf("tuesday: %s", page)
	}
	_, page = b.submit(base+"/schleife", page, map[string]string{
		"op": "period", "name": "Advent", "start": "2026-12-01", "end": "2026-12-14", "playlist_id": standardID,
	}, http.StatusOK)
	if !strings.Contains(page, "Advent, 2026-12-01 bis 2026-12-14") || strings.Contains(page, "Noch kein Zeitraum.") {
		t.Fatalf("period: %s", page)
	}
	_, badDate := b.submit(base+"/schleife", page, map[string]string{
		"op": "period", "name": "Rückwärts", "start": "2026-12-14", "end": "2026-12-01",
	}, http.StatusBadRequest)
	if !strings.Contains(badDate, "Datum ist ungültig") {
		t.Fatalf("dates: %s", badDate)
	}
}

func TestBrowserDeviceName(t *testing.T) {
	t.Parallel()
	ts := start(t)
	b := newBrowser(t, ts.URL)
	setup := b.get("/", http.StatusOK)
	_, home := b.submit("/einrichten", setup, map[string]string{
		"name": "Plattform", "email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	_, created := b.submit("/kunden", home, map[string]string{
		"name": "Café Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	_, login := b.submit("/abmelden", created, nil, http.StatusOK)
	_, page := b.submit("/anmelden", login, map[string]string{
		"email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)

	oldID, oldSecret := testDevice(t)
	old := deviceClient{t: t, base: ts.URL, id: oldID, secret: oldSecret}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	old.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": oldID, "secret": oldSecret}, &hello, http.StatusOK)
	_, page = b.submit("/koppeln", page, map[string]string{"code": hello.PairingCode}, http.StatusOK)
	if !strings.Contains(page, "Ohne Namen") || !strings.Contains(page, oldID) || !strings.Contains(page, "Gerät löschen") || strings.Contains(page, "Bisherigen Namen zuordnen") {
		t.Fatalf("unnamed: %s", page)
	}

	namedURL, page := b.submit("/geraete", page, map[string]string{
		"op": "name", "device_id": oldID, "name": "  Theke   &   Bar  ",
	}, http.StatusOK)
	if !strings.Contains(namedURL.RawQuery, "hinweis=name") || !strings.Contains(page, "Name ist gespeichert") || !strings.Contains(page, "Theke &amp; Bar") {
		t.Fatalf("named: %s\n%s", namedURL, page)
	}
	if strings.Contains(page, "Freie Balken") || !strings.Contains(page, "Ausrichtung speichern") || !strings.Contains(page, "Quer, überkopf") || !strings.Contains(page, "Standort speichern") || !strings.Contains(page, `id="map-`+oldID+`"`) || !strings.Contains(page, `id="place-`+oldID+`"`) || !strings.Contains(page, "Bei Fehlern das Log hochladen") {
		t.Fatalf("device page: %s", page)
	}
	page = b.get("/rand", http.StatusOK)
	if !strings.Contains(page, "Freie Balken") || !strings.Contains(page, "Nur Hintergrund") || !strings.Contains(page, `name="color"`) || !strings.Contains(page, `href="/rand"`) {
		t.Fatalf("margin form: %s", page)
	}
	orientURL, page := b.submit("/geraete", page, map[string]string{
		"op": "orientation", "device_id": oldID, "lage": "portrait-left",
	}, http.StatusOK)
	if !strings.Contains(orientURL.RawQuery, "hinweis=ausrichtung") || !strings.Contains(page, "Ausrichtung ist gespeichert") || !strings.Contains(page, "hochkant, linke Kante unten") || !strings.Contains(page, `value="portrait-left" selected`) {
		t.Fatalf("orientation: %s\n%s", orientURL, page)
	}
	marginURL, page := b.submit("/rand", page, map[string]string{
		"op": "margin", "device_id": oldID, "mode": "qr", "text": "Mittagstisch 11–14 Uhr", "url": "https://cafe.example/karte", "color": "#1f6b4a",
	}, http.StatusOK)
	if !strings.Contains(marginURL.RawQuery, "hinweis=rand") || !strings.Contains(page, "Rand ist gespeichert") || !strings.Contains(page, "Mittagstisch 11–14 Uhr") || !strings.Contains(page, "https://cafe.example/karte") || !strings.Contains(page, `value="#1f6b4a"`) {
		t.Fatalf("margin: %s\n%s", marginURL, page)
	}
	page = b.get("/geraete", http.StatusOK)
	logURL, page := b.submit("/geraete", page, map[string]string{
		"op": "logs", "device_id": oldID, "log_upload": "ja",
	}, http.StatusOK)
	if !strings.Contains(logURL.RawQuery, "hinweis=logs") || !strings.Contains(page, "Log-Upload ist gespeichert") || !strings.Contains(page, `name="log_upload" value="ja" checked`) {
		t.Fatalf("logs: %s\n%s", logURL, page)
	}
	old.json(http.MethodPost, "/v1/logs", map[string]string{
		"reason": "player", "text": "bild fehlt",
	}, nil, http.StatusNoContent)
	page = b.get("/geraete", http.StatusOK)
	if !strings.Contains(page, "Letztes Log") || !strings.Contains(page, "bild fehlt") || !strings.Contains(page, "player") {
		t.Fatalf("uploaded log: %s", page)
	}

	newID, newSecret := testDevice(t)
	fresh := deviceClient{t: t, base: ts.URL, id: newID, secret: newSecret}
	fresh.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": newID, "secret": newSecret}, &hello, http.StatusOK)
	_, page = b.submit("/koppeln", page, map[string]string{"code": hello.PairingCode}, http.StatusOK)
	if !strings.Contains(page, newID) || !strings.Contains(page, "Bisherigen Namen zuordnen") || !strings.Contains(page, oldID) {
		t.Fatalf("second: %s", page)
	}

	_, clash := b.submit("/geraete", page, map[string]string{
		"op": "name", "device_id": newID, "name": "theke & bar",
	}, http.StatusConflict)
	if !strings.Contains(clash, "diesem Namen zuordnen") {
		t.Fatalf("clash: %s", clash)
	}

	adoptedURL, page := b.submit("/geraete", clash, map[string]string{
		"op": "adopt", "device_id": newID, "from_id": oldID,
	}, http.StatusOK)
	if !strings.Contains(adoptedURL.RawQuery, "hinweis=uebernommen") || !strings.Contains(page, "Der alte Pi ist entfernt") || !strings.Contains(page, newID) || strings.Contains(page, oldID) || !strings.Contains(page, "Theke &amp; Bar") {
		t.Fatalf("adopted: %s\n%s", adoptedURL, page)
	}

	goneURL, page := b.submit("/geraete", page, map[string]string{
		"op": "delete", "device_id": newID,
	}, http.StatusOK)
	if !strings.Contains(goneURL.RawQuery, "hinweis=geloescht") || !strings.Contains(page, "Gerät ist entfernt") || !strings.Contains(page, "Noch kein Gerät") || strings.Contains(page, newID) {
		t.Fatalf("deleted: %s\n%s", goneURL, page)
	}
}

func TestBrowserDeleteCustomer(t *testing.T) {
	t.Parallel()
	ts := start(t)
	b := newBrowser(t, ts.URL)
	setup := b.get("/", http.StatusOK)
	_, home := b.submit("/einrichten", setup, map[string]string{
		"name": "Plattform", "email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	_, forbidden := b.submit("/loeschen", home, map[string]string{"confirm": "ja"}, http.StatusForbidden)
	if !strings.Contains(forbidden, "Ein Kundenkonto löscht sich selbst") {
		t.Fatalf("admin: %s", forbidden)
	}

	loc, page := b.submit("/kunden", home, map[string]string{
		"name": "Café Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	customerPath := strings.TrimSuffix(loc.Path, "/geraete")
	if !strings.Contains(page, "Konto löschen") || !strings.Contains(page, `action="`+customerPath+`/loeschen"`) || !strings.Contains(page, "Kundenkonto löschen") {
		t.Fatalf("admin form: %s", page)
	}
	_, missing := b.submit(customerPath+"/loeschen", page, nil, http.StatusBadRequest)
	if !strings.Contains(missing, "Bitte das Löschen bestätigen") {
		t.Fatalf("confirm: %s", missing)
	}

	_, login := b.submit("/abmelden", missing, nil, http.StatusOK)
	_, own := b.submit("/anmelden", login, map[string]string{
		"email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.Contains(own, `action="/loeschen"`) || !strings.Contains(own, ">Konto löschen<") {
		t.Fatalf("customer form: %s", own)
	}
	goneURL, gone := b.submit("/loeschen", own, map[string]string{"confirm": "ja"}, http.StatusOK)
	if !strings.Contains(goneURL.RawQuery, "hinweis=konto-weg") || !strings.Contains(gone, "Kundenkonto ist gelöscht") || !strings.Contains(gone, ">Anmelden<") {
		t.Fatalf("gone: %s\n%s", goneURL, gone)
	}

	_, home = b.submit("/anmelden", gone, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	if strings.Contains(home, "Café Nord") {
		t.Fatalf("still listed: %s", home)
	}
	loc, page = b.submit("/kunden", home, map[string]string{
		"name": "Zweiter", "email": "zweiter@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	listURL, list := b.submit(strings.TrimSuffix(loc.Path, "/geraete")+"/loeschen", page, map[string]string{"confirm": "ja"}, http.StatusOK)
	if !strings.Contains(listURL.RawQuery, "hinweis=konto-weg") || strings.Contains(list, "Zweiter") || !strings.Contains(list, "Kundenkonto ist gelöscht") {
		t.Fatalf("admin delete: %s\n%s", listURL, list)
	}
}

func detailsOpen(body, summary string) bool {
	needle := "<summary>" + summary + "</summary>"
	i := strings.Index(body, needle)
	if i < 0 {
		return false
	}
	start := strings.LastIndex(body[:i], "<details")
	if start < 0 {
		return false
	}
	return strings.Contains(body[start:i], " open")
}

func hiddenAfter(t *testing.T, body, marker, name string) string {
	t.Helper()
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("%s missing: %s", marker, body)
	}
	return hiddenValue(t, body[i:], name)
}

func hiddenValue(t *testing.T, body, name string) string {
	t.Helper()
	needle := `name="` + name + `" value="`
	i := strings.Index(body, needle)
	if i < 0 || len(body) < i+len(needle)+32 {
		t.Fatalf("%s missing: %s", name, body)
	}
	return body[i+len(needle) : i+len(needle)+32]
}

func mediaID(t *testing.T, body string) string {
	t.Helper()
	const needle = `src="/medien/`
	i := strings.Index(body, needle)
	if i < 0 || len(body) < i+len(needle)+32 {
		t.Fatalf("media id missing: %s", body)
	}
	return body[i+len(needle) : i+len(needle)+32]
}

func TestBrowserUpdateWhenVersionsDiffer(t *testing.T) {
	t.Parallel()
	ts, _, dir := startServer(t)
	b := newBrowser(t, ts.URL)
	setup := b.get("/", http.StatusOK)
	_, home := b.submit("/einrichten", setup, map[string]string{
		"name": "Plattform", "email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	createdURL, created := b.submit("/kunden", home, map[string]string{
		"name": "Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.HasSuffix(createdURL.Path, "/geraete") {
		t.Fatalf("kunde %s", createdURL)
	}

	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret, version: "1.5", board: "pi4"}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &hello, http.StatusOK)
	customer := strings.TrimSuffix(createdURL.Path, "/geraete")
	_, paired := b.submit(customer+"/koppeln", created, map[string]string{"code": hello.PairingCode}, http.StatusOK)
	if strings.Contains(paired, "Jetzt aktualisieren") {
		t.Fatalf("ohne angebot: %s", paired)
	}

	writeBoardOffer(t, dir, "pi4", "1.6", "stand 1.6\nalle\n")
	page := b.get(createdURL.Path, http.StatusOK)
	for _, want := range []string{"1.5", "Stand 1.6 ist veröffentlicht", "Das Gerät holt ihn in der Nacht.", "Jetzt aktualisieren"} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing %q in %s", want, page)
		}
	}
	_, updated := b.submit(createdURL.Path, page, map[string]string{
		"op": "update", "device_id": id,
	}, http.StatusOK)
	if strings.Contains(updated, "Jetzt aktualisieren") || !strings.Contains(updated, "Das Gerät holt den Stand beim nächsten Kontakt.") || !strings.Contains(updated, "Das Gerät holt ihn beim nächsten Kontakt.") {
		t.Fatalf("nach dem knopf: %s", updated)
	}
	body, err := os.ReadFile(filepath.Join(dir, "updates", "pi4.angebot"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "sofort "+id) {
		t.Fatalf("angebot %s", body)
	}

	dev.version = "1.6"
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &struct{}{}, http.StatusOK)
	same := b.get(createdURL.Path, http.StatusOK)
	if strings.Contains(same, "Jetzt aktualisieren") || strings.Contains(same, "Stand 1.6 ist veröffentlicht") {
		t.Fatalf("gleiche version: %s", same)
	}
}

func TestBrowserShowsCardUse(t *testing.T) {
	t.Parallel()
	ts, _, _ := startServer(t)
	b := newBrowser(t, ts.URL)
	setup := b.get("/", http.StatusOK)
	_, home := b.submit("/einrichten", setup, map[string]string{
		"name": "Plattform", "email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	createdURL, created := b.submit("/kunden", home, map[string]string{
		"name": "Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)

	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &hello, http.StatusOK)
	customer := strings.TrimSuffix(createdURL.Path, "/geraete")
	_, paired := b.submit(customer+"/koppeln", created, map[string]string{"code": hello.PairingCode}, http.StatusOK)
	if strings.Contains(paired, "GB frei") || strings.Contains(paired, "MB frei") {
		t.Fatalf("vor der meldung: %s", paired)
	}

	dev.free = "8388608000"
	dev.total = "8912896000"
	dev.images = "12"
	dev.videos = "3"
	dev.json(http.MethodGet, "/v1/sync", nil, &struct{}{}, http.StatusOK)
	page := b.get(createdURL.Path, http.StatusOK)
	want := "7,8 GB von 8,3 GB frei · 12 Bilder · 3 Videos"
	if !strings.Contains(page, want) {
		t.Fatalf("missing %q in %s", want, page)
	}
}

func TestBrowserShowsSpotBars(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}
	b := newBrowser(t, ts.URL)
	login := b.get("/", http.StatusOK)
	_, home := b.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	loc, _ := b.submit("/kunden", home, map[string]string{
		"name": "Café Nord", "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	base := strings.TrimSuffix(loc.Path, "/geraete")

	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret, width: 3440, height: 1440}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]any{
		"id": id, "secret": secret, "width": 3440, "height": 1440,
	}, &hello, http.StatusOK)
	_, page := b.submit(base+"/koppeln", b.get(base+"/geraete", http.StatusOK), map[string]string{"code": hello.PairingCode}, http.StatusOK)
	if !strings.Contains(page, "3440×1440") {
		t.Fatalf("screen: %s", page)
	}

	page = b.get(base+"/bilder", http.StatusOK)
	_, page = b.submitFile(base+"/medien", page, "hoch.png", pngBytes(t, 30, 60), http.StatusOK)
	if !strings.Contains(page, "30×60") || !strings.Contains(page, "Einblendung möglich") || !strings.Contains(page, "links und rechts") {
		t.Fatalf("bars: %s", page)
	}

	page = b.get(base+"/geraete", http.StatusOK)
	_, page = b.submit(base+"/geraete", page, map[string]string{
		"op": "orientation", "device_id": id, "lage": "portrait-left",
	}, http.StatusOK)
	if !strings.Contains(page, "hochkant, linke Kante unten") {
		t.Fatalf("turned: %s", page)
	}
	page = b.get(base+"/bilder", http.StatusOK)
	if !strings.Contains(page, "Einblendung möglich") {
		t.Fatalf("turned bars: %s", page)
	}

	page = b.get(base+"/geraete", http.StatusOK)
	placeURL, page := b.submit(base+"/geraete", page, map[string]string{
		"op": "location", "device_id": id, "address": "Markt 1, Berlin", "latitude": "52.520000", "longitude": "13.405000", "timezone": "Europe/Berlin",
	}, http.StatusOK)
	if !strings.Contains(placeURL.RawQuery, "hinweis=standort") || !strings.Contains(page, "Standort ist gespeichert") || !strings.Contains(page, "Markt 1, Berlin") || !strings.Contains(page, `id="place-`+id+`"`) {
		t.Fatalf("place: %s\n%s", placeURL, page)
	}
	_, badPlace := b.submit(base+"/geraete", page, map[string]string{
		"op": "location", "device_id": id, "address": "Markt 1, Berlin", "timezone": "Europe/Berlin",
	}, http.StatusBadRequest)
	if !strings.Contains(badPlace, "Standort fehlt") || !strings.Contains(badPlace, `id="place-`+id+`" class="window place" open`) {
		t.Fatalf("place error: %s", badPlace)
	}

	_, page = b.submit(base+"/geraete", page, map[string]string{
		"op": "orientation", "device_id": id, "lage": "landscape-top",
	}, http.StatusOK)
	if !strings.Contains(page, "quer, überkopf") || !strings.Contains(page, `value="landscape-top" selected`) {
		t.Fatalf("upside: %s", page)
	}
}

func TestBrowserCustomerTitleAndPublicMap(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}

	guest := newBrowser(t, ts.URL)
	empty := guest.get("/karte", http.StatusOK)
	if !strings.Contains(empty, `id="firmenkarte"`) || strings.Contains(empty, "Abmelden") || strings.Contains(empty, `class="brand"`) {
		t.Fatalf("empty map: %s", empty)
	}

	b := newBrowser(t, ts.URL)
	login := b.get("/", http.StatusOK)
	_, home := b.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	if !strings.Contains(home, `href="/karte"`) || !strings.Contains(home, `name="title"`) {
		t.Fatalf("customers: %s", home)
	}

	const bakery = `Bäckerei <Nord>`
	loc, page := b.submit("/kunden", home, map[string]string{
		"name": "Nord", "title": bakery, "email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	base := strings.TrimSuffix(loc.Path, "/geraete")
	if !strings.Contains(page, "Bäckerei &lt;Nord&gt;") || !strings.Contains(page, `value="Bäckerei &lt;Nord&gt;"`) {
		t.Fatalf("created title: %s", page)
	}

	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &hello, http.StatusOK)
	_, page = b.submit(base+"/koppeln", page, map[string]string{"code": hello.PairingCode}, http.StatusOK)
	_, page = b.submit(base+"/geraete", page, map[string]string{
		"op": "location", "device_id": id, "address": "Markt 1, Berlin", "latitude": "52.520000", "longitude": "13.405000", "timezone": "Europe/Berlin",
	}, http.StatusOK)

	home = b.get("/", http.StatusOK)
	_, south := b.submit("/kunden", home, map[string]string{
		"name": "Süd", "email": "sued@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.Contains(south, ">Süd<") {
		t.Fatalf("default title: %s", south)
	}
	southUser := newUser(t, ts.URL)
	southUser.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email": "sued@example.de", "password": "kunden-passwort",
	}, nil, http.StatusOK)
	southUser.json(http.MethodPut, "/v1/location", map[string]any{
		"address": "Rathausmarkt 1, Hamburg", "latitude": 53.550000, "longitude": 9.993000,
	}, nil, http.StatusOK)

	home = b.get("/", http.StatusOK)
	_, hidden := b.submit("/kunden", home, map[string]string{
		"name": "Ohne Ort", "email": "ohne@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.Contains(hidden, "Ohne Ort") {
		t.Fatalf("hidden customer: %s", hidden)
	}

	karte := guest.get("/karte", http.StatusOK)
	for _, want := range []string{`data-title="Bäckerei &lt;Nord&gt;"`, `data-lat="52.520000"`, `data-lon="13.405000"`, `data-title="Süd"`, `data-lat="53.550000"`, `data-lon="9.993000"`, "leaflet.js"} {
		if !strings.Contains(karte, want) {
			t.Fatalf("missing %q in %s", want, karte)
		}
	}
	for _, hide := range []string{"nord@example.de", "sued@example.de", "ohne@example.de", "Ohne Ort", "Abmelden", "leitung@example.de"} {
		if strings.Contains(karte, hide) {
			t.Fatalf("leaked %q in %s", hide, karte)
		}
	}

	page = b.get(base+"/geraete", http.StatusOK)
	titleURL, page := b.submit(base+"/titel", page, map[string]string{"title": "  Café   Nord  "}, http.StatusOK)
	if !strings.Contains(titleURL.RawQuery, "hinweis=titel") || !strings.Contains(page, "Titel ist gespeichert") || !strings.Contains(page, ">Café Nord<") {
		t.Fatalf("admin title: %s\n%s", titleURL, page)
	}
	_, bad := b.submit(base+"/titel", page, map[string]string{"title": " "}, http.StatusBadRequest)
	if !strings.Contains(bad, "Titel fehlt oder ist zu lang") {
		t.Fatalf("empty title: %s", bad)
	}

	_, login = b.submit("/abmelden", bad, nil, http.StatusOK)
	_, own := b.submit("/anmelden", login, map[string]string{
		"email": "nord@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	ownURL, own := b.submit("/titel", own, map[string]string{"title": "Bäckerei Nord"}, http.StatusOK)
	if ownURL.Path != "/geraete" || !strings.Contains(own, ">Bäckerei Nord<") {
		t.Fatalf("own title: %s\n%s", ownURL, own)
	}

	karte = guest.get("/karte", http.StatusOK)
	if !strings.Contains(karte, `data-title="Bäckerei Nord"`) || strings.Contains(karte, "Café Nord") {
		t.Fatalf("updated map: %s", karte)
	}
}

func TestBrowserSelfRegister(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}

	b := newBrowser(t, ts.URL)
	home := b.get("/", http.StatusOK)
	if !strings.Contains(home, "Werbung und Hinweise aus der Umgebung") || !strings.Contains(home, "Umgebung, 10 km") || strings.Contains(home, "Konto anlegen</button>") {
		t.Fatalf("landing: %s", home)
	}
	login := b.get("/anmelden", http.StatusOK)
	if !strings.Contains(login, ">Anmelden<") || strings.Contains(login, `action="/registrieren"`) || !strings.Contains(login, "Administrator") {
		t.Fatalf("login: %s", login)
	}
	register := b.get("/registrieren", http.StatusOK)
	if !strings.Contains(register, ">Konto anlegen<") || strings.Contains(register, `action="/anmelden"`) {
		t.Fatalf("register: %s", register)
	}

	_, short := b.submit("/registrieren", register, map[string]string{
		"name": "Bäckerei West", "email": "west@example.de", "password": "kurz",
	}, http.StatusBadRequest)
	if !strings.Contains(short, "Passwort muss zwischen 8 und 72 Zeichen lang sein") || !strings.Contains(short, `value="Bäckerei West"`) || !strings.Contains(short, `action="/registrieren"`) {
		t.Fatalf("short password: %s", short)
	}

	_, pending := b.submit("/registrieren", short, map[string]string{
		"name": "Bäckerei West", "title": "Westbäckerei", "email": "west@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.Contains(pending, "Bitte die E-Mail bestätigen") || !strings.Contains(pending, "west@example.de") {
		t.Fatalf("pending: %s", pending)
	}

	_, blocked := b.submit("/anmelden", pending, map[string]string{
		"email": "west@example.de", "password": "kunden-passwort",
	}, http.StatusForbidden)
	if !strings.Contains(blocked, "Bitte zuerst die E-Mail bestätigen") {
		t.Fatalf("blocked: %s", blocked)
	}

	token := confirmToken(t, ts.URL, "west@example.de")
	confirmed := b.get("/bestaetigen?token="+token, http.StatusOK)
	if !strings.Contains(confirmed, "E-Mail ist bestätigt") || strings.Contains(confirmed, `action="/registrieren"`) {
		t.Fatalf("confirmed: %s", confirmed)
	}

	register = b.get("/registrieren", http.StatusOK)
	_, taken := b.submit("/registrieren", register, map[string]string{
		"name": "Andere", "email": "west@example.de", "password": "kunden-passwort",
	}, http.StatusConflict)
	if !strings.Contains(taken, "E-Mail ist bereits registriert") || !strings.Contains(taken, `value="west@example.de"`) || !strings.Contains(taken, `action="/registrieren"`) {
		t.Fatalf("taken: %s", taken)
	}

	_, own := b.submit("/anmelden", taken, map[string]string{
		"email": "west@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.Contains(own, ">Westbäckerei<") || strings.Contains(own, "Kundenkonto anlegen") {
		t.Fatalf("signed in: %s", own)
	}
}

func TestBrowserMailSettings(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}
	admin := newBrowser(t, ts.URL)
	login := admin.get("/", http.StatusOK)
	_, home := admin.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	if !strings.Contains(home, `href="/mail"`) || strings.Contains(home, `action="/mail"`) {
		t.Fatalf("admin menu: %s", home)
	}
	mailPage := admin.get("/mail", http.StatusOK)
	if !strings.Contains(mailPage, "Mailserver") || !strings.Contains(mailPage, `action="/mail"`) {
		t.Fatalf("mail form: %s", mailPage)
	}
	_, saved := admin.submit("/mail", mailPage, map[string]string{
		"host": "smtp.example.de", "port": "587", "username": "screeno",
		"password": "geheim", "sender": "noreply@example.de", "tls_mode": "starttls",
	}, http.StatusOK)
	if !strings.Contains(saved, "Mailserver ist gespeichert") || !strings.Contains(saved, `value="smtp.example.de"`) || !strings.Contains(saved, "unverändert lassen") {
		t.Fatalf("saved: %s", saved)
	}
}

func TestBrowserCustomerSearchAndPages(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}
	admin := newBrowser(t, ts.URL)
	login := admin.get("/anmelden", http.StatusOK)
	_, home := admin.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	for i := 1; i <= 21; i++ {
		n := strconv.Itoa(i)
		_, home = admin.submit("/kunden", home, map[string]string{
			"name": "Laden " + n, "email": "laden" + n + "@example.de", "password": "kunden-passwort",
		}, http.StatusOK)
		home = admin.get("/", http.StatusOK)
	}
	if !strings.Contains(home, "21 Konten") || !strings.Contains(home, "Seite 1 von 2") || !strings.Contains(home, "Weiter") {
		t.Fatalf("page 1: %s", home)
	}
	page2 := admin.get("/?seite=2", http.StatusOK)
	if !strings.Contains(page2, "Seite 2 von 2") || !strings.Contains(page2, "Zurück") {
		t.Fatalf("page 2: %s", page2)
	}
	found := admin.get("/?q=Laden+21", http.StatusOK)
	if !strings.Contains(found, "laden21@example.de") || strings.Contains(found, "laden1@example.de") || !strings.Contains(found, "1 Konten") {
		t.Fatalf("search: %s", found)
	}
	if !strings.Contains(found, `href="/kunden/`) || !strings.Contains(found, "/geraete") {
		t.Fatalf("account link: %s", found)
	}
}

func TestEmailConfirmationAPI(t *testing.T) {
	t.Parallel()
	ts, _, _ := startServer(t)
	user := newUser(t, ts.URL)
	user.skipConfirm = true
	var created accountBody
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "neu@example.de", "password": "geheimnis-1", "name": "Neu",
	}, &created, http.StatusCreated)
	user.json(http.MethodGet, "/v1/me", nil, nil, http.StatusUnauthorized)
	user.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email": "neu@example.de", "password": "geheimnis-1",
	}, nil, http.StatusForbidden)

	token := confirmToken(t, ts.URL, "neu@example.de")
	var confirmed accountBody
	user.json(http.MethodPost, "/v1/confirmations", map[string]string{"token": token}, &confirmed, http.StatusOK)
	if confirmed.ID != created.ID {
		t.Fatalf("confirm %+v", confirmed)
	}
	user.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email": "neu@example.de", "password": "geheimnis-1",
	}, nil, http.StatusOK)
	user.json(http.MethodGet, "/v1/me", nil, nil, http.StatusOK)
}

func TestRegisterNeedsMail(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServerMail(t, false)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "ohne@example.de", "password": "geheimnis-1", "name": "Ohne",
	}, nil, http.StatusServiceUnavailable)

	admin := newBrowser(t, ts.URL)
	login := admin.get("/", http.StatusOK)
	_, _ = admin.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	mailPage := admin.get("/mail", http.StatusOK)
	_, saved := admin.submit("/mail", mailPage, map[string]string{
		"host": "127.0.0.1", "port": "1", "sender": "noreply@example.de", "tls_mode": "none",
	}, http.StatusOK)
	if !strings.Contains(saved, "Mailserver ist gespeichert") {
		t.Fatalf("saved: %s", saved)
	}
	user.skipConfirm = true
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "ohne@example.de", "password": "geheimnis-1", "name": "Ohne",
	}, nil, http.StatusInternalServerError)
}

func TestBrowserCustomerAddress(t *testing.T) {
	t.Parallel()
	ts, srv, _ := startServer(t)
	if _, err := srv.BootstrapAdmin(context.Background(), "leitung@example.de", "admin-passwort", "Plattform"); err != nil {
		t.Fatal(err)
	}

	admin := newBrowser(t, ts.URL)
	login := admin.get("/", http.StatusOK)
	_, home := admin.submit("/anmelden", login, map[string]string{
		"email": "leitung@example.de", "password": "admin-passwort",
	}, http.StatusOK)
	loc, page := admin.submit("/kunden", home, map[string]string{
		"name": "Bäckerei Süd", "email": "sued@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	base := strings.TrimSuffix(loc.Path, "/geraete")
	if !strings.Contains(page, "Noch keine Adresse") || !strings.Contains(page, "Du siehst das Konto dieses Kunden") {
		t.Fatalf("empty address: %s", page)
	}

	_, bad := admin.submit(base+"/standort", page, map[string]string{
		"address": "Rathausmarkt 1, Hamburg", "timezone": "Europe/Berlin",
	}, http.StatusBadRequest)
	if !strings.Contains(bad, "Standort fehlt") || !strings.Contains(bad, `id="place-konto" class="window place" open`) {
		t.Fatalf("missing point: %s", bad)
	}

	placeURL, page := admin.submit(base+"/standort", page, map[string]string{
		"address": "Rathausmarkt 1, Hamburg", "latitude": "53.550000", "longitude": "9.993000", "timezone": "Europe/Berlin",
	}, http.StatusOK)
	if !strings.Contains(placeURL.RawQuery, "hinweis=adresse") || !strings.Contains(page, "Adresse ist gespeichert") || !strings.Contains(page, "Rathausmarkt 1, Hamburg") {
		t.Fatalf("admin address: %s\n%s", placeURL, page)
	}

	guest := newBrowser(t, ts.URL)
	karte := guest.get("/karte", http.StatusOK)
	for _, want := range []string{`data-title="Bäckerei Süd"`, `data-lat="53.550000"`, `data-lon="9.993000"`} {
		if !strings.Contains(karte, want) {
			t.Fatalf("missing %q in %s", want, karte)
		}
	}

	customer := newBrowser(t, ts.URL)
	login = customer.get("/", http.StatusOK)
	_, own := customer.submit("/anmelden", login, map[string]string{
		"email": "sued@example.de", "password": "kunden-passwort",
	}, http.StatusOK)
	if !strings.Contains(own, "Rathausmarkt 1, Hamburg") || !strings.Contains(own, `action="/standort"`) {
		t.Fatalf("customer sees address: %s", own)
	}
	ownURL, own := customer.submit("/standort", own, map[string]string{
		"address": "Jungfernstieg 1, Hamburg", "latitude": "53.553000", "longitude": "9.993000", "timezone": "Europe/Berlin",
	}, http.StatusOK)
	if ownURL.Path != "/geraete" || !strings.Contains(own, "Jungfernstieg 1, Hamburg") {
		t.Fatalf("own address: %s\n%s", ownURL, own)
	}

	bilder := customer.get("/bilder", http.StatusOK)
	if !strings.Contains(bilder, "Jungfernstieg 1, Hamburg") || !strings.Contains(bilder, `id="map-konto"`) {
		t.Fatalf("address on images: %s", bilder)
	}

	karte = guest.get("/karte", http.StatusOK)
	if !strings.Contains(karte, `data-lat="53.553000"`) || strings.Contains(karte, `data-lat="53.550000"`) {
		t.Fatalf("moved pin: %s", karte)
	}
}

func writeBoardOffer(t *testing.T, dir, board, version, text string) {
	t.Helper()
	updates := filepath.Join(dir, "updates")
	if err := os.MkdirAll(updates, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "screeno-" + version + "-" + board + "-update.img.zst"
	for _, path := range []string{filepath.Join(updates, name), filepath.Join(updates, name+".sig")} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(updates, board+".angebot"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

type browser struct {
	t    *testing.T
	base string
	http *http.Client
}

func newBrowser(t *testing.T, base string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, base: base, http: &http.Client{Jar: jar}}
}

func (b *browser) get(path string, status int) string {
	b.t.Helper()
	resp, err := b.http.Get(b.base + path)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	if resp.StatusCode != status {
		b.t.Fatalf("GET %s: status %d want %d\n%s", path, resp.StatusCode, status, buf)
	}
	if status == http.StatusOK && !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		b.t.Fatalf("content-type %s", resp.Header.Get("Content-Type"))
	}
	return string(buf)
}

func (b *browser) submit(path, page string, fields map[string]string, status int) (*url.URL, string) {
	b.t.Helper()
	form := url.Values{}
	for k, v := range fields {
		form.Set(k, v)
	}
	return b.postForm(path, page, form, status)
}

func (b *browser) postForm(path, page string, fields url.Values, status int) (*url.URL, string) {
	b.t.Helper()
	form := url.Values{}
	for k, values := range fields {
		for _, v := range values {
			form.Add(k, v)
		}
	}
	form.Set("csrf", csrfToken(b.t, page))
	resp, err := b.http.PostForm(b.base+path, form)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	if resp.StatusCode != status {
		b.t.Fatalf("POST %s: status %d want %d\n%s", path, resp.StatusCode, status, buf)
	}
	return resp.Request.URL, string(buf)
}

func (b *browser) submitFile(path, page, filename string, data []byte, status int) (*url.URL, string) {
	b.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("csrf", csrfToken(b.t, page)); err != nil {
		b.t.Fatal(err)
	}
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		b.t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		b.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, b.base+path, &buf)
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	if resp.StatusCode != status {
		b.t.Fatalf("POST %s: status %d want %d\n%s", path, resp.StatusCode, status, body)
	}
	return resp.Request.URL, string(body)
}

func (b *browser) submitFiles(path, page string, files map[string][]byte, status int) (*url.URL, string) {
	b.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("csrf", csrfToken(b.t, page)); err != nil {
		b.t.Fatal(err)
	}
	for name, data := range files {
		part, err := w.CreateFormFile("file", name)
		if err != nil {
			b.t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			b.t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		b.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, b.base+path, &buf)
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	if resp.StatusCode != status {
		b.t.Fatalf("POST %s: status %d want %d\n%s", path, resp.StatusCode, status, body)
	}
	return resp.Request.URL, string(body)
}

func csrfToken(t *testing.T, body string) string {
	t.Helper()
	const needle = `name="csrf" value="`
	i := strings.Index(body, needle)
	if i < 0 {
		t.Fatalf("csrf missing: %s", body)
	}
	rest := body[i+len(needle):]
	j := strings.IndexByte(rest, '"')
	if j != 64 {
		t.Fatalf("csrf len %d", j)
	}
	return rest[:j]
}
