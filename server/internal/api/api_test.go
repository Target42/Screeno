package api_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"screeno/server/internal/api"
	"screeno/server/internal/domain"
	"screeno/server/internal/schedule"
	"screeno/server/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	os.Exit(m.Run())
}

func TestReferrerPolicyAllowsMapTiles(t *testing.T) {
	t.Parallel()
	ts := start(t)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Fatalf("Referrer-Policy %q", got)
	}
}

func TestAccountPairUploadLoop(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)

	var me accountBody
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email":    "cafe@example.de",
		"password": "geheimnis-1",
		"name":     "Café Sonnenschein",
	}, &me, http.StatusCreated)
	if me.Name != "Café Sonnenschein" || me.Email != "cafe@example.de" || me.Title != "Café Sonnenschein" {
		t.Fatalf("account %+v", me)
	}

	var again accountBody
	user.json(http.MethodGet, "/v1/me", nil, &again, http.StatusOK)
	if again.ID != me.ID {
		t.Fatalf("me %+v", again)
	}
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email":    "cafe@example.de",
		"password": "geheimnis-1",
		"name":     "Noch einmal",
	}, nil, http.StatusConflict)

	var groups []groupBody
	user.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	if len(groups) != 1 || groups[0].Name != domain.DefaultGroupName {
		t.Fatalf("groups %+v", groups)
	}
	var empty loopBody
	user.json(http.MethodGet, "/v1/groups/"+groups[0].ID+"/loop", nil, &empty, http.StatusOK)
	if len(empty.Items) != 0 {
		t.Fatalf("loop %+v", empty)
	}

	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret}
	var hello map[string]any
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &hello, http.StatusOK)
	if hello["paired"] != false {
		t.Fatalf("hello %+v", hello)
	}
	code, _ := hello["pairing_code"].(string)
	if len(code) != 6 {
		t.Fatalf("code %q", code)
	}

	var sync map[string]any
	dev.json(http.MethodGet, "/v1/sync", nil, &sync, http.StatusOK)
	if sync["pairing_code"] != code || sync["paired"] != false {
		t.Fatalf("sync %+v", sync)
	}
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": "000000"}, nil, http.StatusNotFound)
	var paired pairBody
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": code}, &paired, http.StatusOK)
	if paired.DeviceID != id || paired.GroupID != groups[0].ID {
		t.Fatalf("paired %+v group %s", paired, groups[0].ID)
	}

	var devices []deviceBody
	user.json(http.MethodGet, "/v1/devices", nil, &devices, http.StatusOK)
	if len(devices) != 1 || devices[0].ID != id || devices[0].GroupID != groups[0].ID {
		t.Fatalf("devices %+v", devices)
	}

	var uploaded mediaBody
	user.upload("spot.png", pngBytes(t, 30, 60), &uploaded, http.StatusCreated)
	if !uploaded.HasPortrait || uploaded.SourceWidth != 30 || uploaded.SourceHeight != 60 {
		t.Fatalf("media %+v", uploaded)
	}

	user.json(http.MethodPut, "/v1/groups/"+groups[0].ID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 31}},
	}, nil, http.StatusBadRequest)
	var loop loopBody
	user.json(http.MethodPut, "/v1/groups/"+groups[0].ID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 0}},
	}, &loop, http.StatusOK)
	if len(loop.Items) != 1 || loop.Items[0].DurationSeconds != domain.DefaultSpotSeconds {
		t.Fatalf("loop %+v", loop)
	}
	if loop.Items[0].PortraitURL == nil || *loop.Items[0].PortraitURL == "" {
		t.Fatalf("portrait url missing: %+v", loop.Items[0])
	}

	var playing map[string]any
	dev.json(http.MethodGet, "/v1/sync", nil, &playing, http.StatusOK)
	if playing["paired"] != true || playing["group_id"] != groups[0].ID {
		t.Fatalf("sync %+v", playing)
	}
	rawItems, _ := playing["loop"].([]any)
	if len(rawItems) != 1 {
		t.Fatalf("sync loop %+v", playing["loop"])
	}

	landscape := dev.bytes(http.MethodGet, "/v1/media/"+uploaded.ID+"/landscape", http.StatusOK)
	img := decodePNG(t, landscape)
	if img.Bounds().Dx() != domain.LandscapeWidth || img.Bounds().Dy() != domain.LandscapeHeight {
		t.Fatalf("landscape %v", img.Bounds())
	}
	assertRed(t, img, 960, 540)
	assertBlack(t, img, 0, 0)

	if uploaded.PortraitURL == nil {
		t.Fatal("portrait url missing")
	}
	portrait := user.bytes(http.MethodGet, *uploaded.PortraitURL, http.StatusOK)
	pimg := decodePNG(t, portrait)
	if pimg.Bounds().Dx() != domain.PortraitWidth || pimg.Bounds().Dy() != domain.PortraitHeight {
		t.Fatalf("portrait %v", pimg.Bounds())
	}
	assertRed(t, pimg, 540, 960)
	assertBlack(t, pimg, 0, 0)

	var window groupBody
	user.json(http.MethodPost, "/v1/groups", map[string]string{"name": "Schaufenster"}, &window, http.StatusCreated)
	user.json(http.MethodPut, "/v1/devices/"+id+"/group", map[string]string{"group_id": window.ID}, nil, http.StatusNoContent)
	var moved map[string]any
	dev.json(http.MethodGet, "/v1/sync", nil, &moved, http.StatusOK)
	if moved["group_id"] != window.ID {
		t.Fatalf("moved %+v", moved)
	}
	if items, _ := moved["loop"].([]any); len(items) != 0 {
		t.Fatalf("new group loop %+v", moved["loop"])
	}
	user.json(http.MethodPut, "/v1/groups/"+window.ID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 12}},
	}, &loop, http.StatusOK)
	if loop.Items[0].DurationSeconds != 12 {
		t.Fatalf("duration %d", loop.Items[0].DurationSeconds)
	}
	dev.json(http.MethodGet, "/v1/sync", nil, &moved, http.StatusOK)
	first, _ := moved["loop"].([]any)[0].(map[string]any)
	if first["duration_seconds"] != float64(12) {
		t.Fatalf("sync item %+v", moved["loop"])
	}

	user.json(http.MethodDelete, "/v1/sessions", nil, nil, http.StatusNoContent)
	user.json(http.MethodGet, "/v1/me", nil, nil, http.StatusUnauthorized)
	user.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email":    "cafe@example.de",
		"password": "falsch-123",
	}, nil, http.StatusUnauthorized)
	user.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email":    "cafe@example.de",
		"password": "geheimnis-1",
	}, &me, http.StatusOK)
	user.json(http.MethodGet, "/v1/me", nil, &again, http.StatusOK)
	if again.ID != me.ID {
		t.Fatalf("after login %+v", again)
	}
}

func TestAmbiguousPairingCode(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "a@example.de", "password": "geheimnis-1", "name": "A",
	}, nil, http.StatusCreated)

	secret := testSecret(t)
	for range 2 {
		id := testUUID(t)
		status := postHello(t, ts.URL, id, secret)
		if status != http.StatusOK {
			t.Fatalf("hello %d", status)
		}
	}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/devices/hello", bytes.NewReader(mustJSON(t, map[string]string{
		"id": testUUID(t), "secret": secret,
	})))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("third hello %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&hello); err != nil {
		t.Fatal(err)
	}
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": hello.PairingCode}, nil, http.StatusConflict)
	var devices []deviceBody
	user.json(http.MethodGet, "/v1/devices", nil, &devices, http.StatusOK)
	if len(devices) != 0 {
		t.Fatalf("devices %+v", devices)
	}
}

func TestRejectsForeignMediaAndBadFile(t *testing.T) {
	t.Parallel()
	ts := start(t)
	owner := newUser(t, ts.URL)
	owner.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "owner@example.de", "password": "geheimnis-1", "name": "Inhaber",
	}, nil, http.StatusCreated)
	var uploaded mediaBody
	owner.upload("logo.png", pngBytes(t, 8, 8), &uploaded, http.StatusCreated)
	if uploaded.HasPortrait {
		t.Fatal("a square image should stay landscape-only")
	}
	owner.upload("bild.gif", []byte("GIF89a not an image"), nil, http.StatusBadRequest)

	other := newUser(t, ts.URL)
	other.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "other@example.de", "password": "geheimnis-1", "name": "Andere",
	}, nil, http.StatusCreated)
	other.bytes(http.MethodGet, uploaded.LandscapeURL, http.StatusNotFound)
	var groups []groupBody
	other.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	other.json(http.MethodPut, "/v1/groups/"+groups[0].ID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 10}},
	}, nil, http.StatusBadRequest)

	id, secret := testDevice(t)
	if postHello(t, ts.URL, id, secret) != http.StatusOK {
		t.Fatal("hello")
	}
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: testSecret(t)}
	dev.json(http.MethodGet, "/v1/sync", nil, nil, http.StatusUnauthorized)
}

func TestGroupWindows(t *testing.T) {
	t.Parallel()
	loc := schedule.Berlin()
	at := time.Date(2026, 11, 25, 12, 30, 0, 0, loc)
	if at.Weekday() != time.Wednesday {
		t.Fatalf("fixture is %s", at.Weekday())
	}
	ts, srv, _ := startServer(t)
	srv.SetClock(func() time.Time { return at })
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "fenster@example.de", "password": "geheimnis-1", "name": "Fenster",
	}, nil, http.StatusCreated)

	var groups []groupBody
	user.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	groupID := groups[0].ID
	var uploaded mediaBody
	user.upload("spot.png", pngBytes(t, 20, 10), &uploaded, http.StatusCreated)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 10}},
	}, nil, http.StatusOK)

	user.json(http.MethodPut, "/v1/groups/"+groupID+"/days/wed", map[string]any{
		"mode":  "own",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 15}},
	}, nil, http.StatusOK)
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/wed/windows", map[string]any{
		"name": "Mittag", "start": "12:00", "end": "12:00",
	}, nil, http.StatusBadRequest)
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/wed/windows", map[string]any{
		"name": "Nacht", "start": "22:00", "end": "06:00",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 7}},
	}, nil, http.StatusBadRequest)
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/tue/windows", windowPayload("Früh", "08:00", "09:00", uploaded.ID, 5), nil, http.StatusBadRequest)

	var lunch windowBody
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/wed/windows", windowPayload("Mittag", "12:00", "13:00", uploaded.ID, 8), &lunch, http.StatusCreated)
	if lunch.Start != "12:00" || lunch.End != "13:00" || lunch.Weekday != "wed" {
		t.Fatalf("lunch %+v", lunch)
	}
	if len(lunch.Items) != 1 || lunch.Items[0].DurationSeconds != 8 {
		t.Fatalf("lunch items %+v", lunch.Items)
	}
	var overlap struct {
		Error string `json:"error"`
	}
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/wed/windows", windowPayload("Zu viel", "12:30", "13:30", uploaded.ID, 9), &overlap, http.StatusConflict)
	if overlap.Error != "Zeitfenster überschneidet sich mit einem anderen" {
		t.Fatal(overlap.Error)
	}
	var evening windowBody
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/wed/windows", windowPayload("Abend", "18:00", "20:00", uploaded.ID, 20), &evening, http.StatusCreated)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/days/thu", map[string]any{
		"mode":  "own",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 6}},
	}, nil, http.StatusOK)
	var untilMidnight windowBody
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/thu/windows", windowPayload("Schluss", "22:00", "00:00", uploaded.ID, 4), &untilMidnight, http.StatusCreated)
	if untilMidnight.End != "24:00" {
		t.Fatalf("end %s", untilMidnight.End)
	}

	id, secret := testDevice(t)
	if postHello(t, ts.URL, id, secret) != http.StatusOK {
		t.Fatal("hello")
	}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &hello, http.StatusOK)
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": hello.PairingCode}, nil, http.StatusOK)

	assertSync(t, dev, "window", lunch.ID, 8)
	setClock(srv, at.Add(3*time.Hour)) // 15:30
	assertSync(t, dev, "day", "", 15)

	var standard loopBody
	user.json(http.MethodGet, "/v1/groups/"+groupID+"/loop", nil, &standard, http.StatusOK)
	if len(standard.Items) != 1 || standard.Items[0].DurationSeconds != 10 {
		t.Fatalf("standard %+v", standard.Items)
	}
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 11}},
	}, nil, http.StatusOK)
	assertSync(t, dev, "day", "", 15)
	setClock(srv, time.Date(2026, 11, 24, 15, 30, 0, 0, loc)) // Dienstag
	assertSync(t, dev, "standard", "", 11)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/days/tue", map[string]any{"mode": "previous"}, nil, http.StatusOK)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/days/mon", map[string]any{
		"mode":  "own",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 14}},
	}, nil, http.StatusOK)
	assertSync(t, dev, "day", "", 14)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/days/mon", map[string]any{
		"mode":  "own",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 16}},
	}, nil, http.StatusOK)
	assertSync(t, dev, "day", "", 16)

	setClock(srv, at)
	assertSync(t, dev, "window", lunch.ID, 8)
	setClock(srv, time.Date(2026, 11, 25, 18, 30, 0, 0, loc))
	assertSync(t, dev, "window", evening.ID, 20)
	setClock(srv, time.Date(2026, 11, 26, 22, 30, 0, 0, loc))
	assertSync(t, dev, "window", untilMidnight.ID, 4)
	setClock(srv, time.Date(2026, 11, 26, 12, 30, 0, 0, loc))
	assertSync(t, dev, "day", "", 6)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/days/thu", map[string]any{"mode": "previous"}, nil, http.StatusOK)
	assertSync(t, dev, "window", lunch.ID, 8)

	var period struct {
		ID string `json:"id"`
	}
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/periods", map[string]any{
		"name": "Advent", "start": "2026-11-20", "end": "2026-11-30",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 4}},
	}, &period, http.StatusCreated)
	setClock(srv, time.Date(2026, 11, 26, 15, 0, 0, 0, loc))
	assertSync(t, dev, "period", "", 4)
	var nikolaus struct {
		ID string `json:"id"`
	}
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/periods", map[string]any{
		"name": "Ein Tag", "start": "2026-11-26", "end": "2026-11-26",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 3}},
	}, &nikolaus, http.StatusCreated)
	assertSync(t, dev, "period", "", 3)
	setClock(srv, time.Date(2026, 11, 27, 15, 0, 0, 0, loc))
	assertSync(t, dev, "period", "", 4)
	setClock(srv, time.Date(2026, 12, 6, 15, 0, 0, 0, loc))
	assertSync(t, dev, "standard", "", 11)

	user.json(http.MethodDelete, "/v1/groups/"+groupID+"/periods/"+nikolaus.ID, nil, nil, http.StatusNoContent)
	user.json(http.MethodDelete, "/v1/groups/"+groupID+"/periods/"+period.ID, nil, nil, http.StatusNoContent)
	user.json(http.MethodDelete, "/v1/groups/"+groupID+"/windows/"+lunch.ID, nil, nil, http.StatusNoContent)
	setClock(srv, at)
	assertSync(t, dev, "day", "", 15)

	user.json(http.MethodPut, "/v1/groups/"+groupID+"/windows/"+evening.ID, windowPayload("Spät", "18:00", "21:00", uploaded.ID, 9), &evening, http.StatusOK)
	if evening.Name != "Spät" || evening.End != "21:00" {
		t.Fatalf("updated %+v", evening)
	}
	setClock(srv, time.Date(2026, 11, 25, 20, 30, 0, 0, loc))
	assertSync(t, dev, "window", evening.ID, 9)

	other := newUser(t, ts.URL)
	other.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "fremd@example.de", "password": "geheimnis-1", "name": "Fremd",
	}, nil, http.StatusCreated)
	other.json(http.MethodPost, "/v1/groups/"+groupID+"/days/wed/windows", windowPayload("Fremd", "08:00", "09:00", uploaded.ID, 5), nil, http.StatusNotFound)
}

func TestDeviceLocation(t *testing.T) {
	t.Parallel()
	berlin := schedule.Berlin()
	at := time.Date(2026, 11, 25, 12, 30, 0, 0, berlin)
	ts, srv, _ := startServer(t)
	setClock(srv, at)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "ort@example.de", "password": "geheimnis-1", "name": "Ort",
	}, nil, http.StatusCreated)

	user.json(http.MethodPut, "/v1/location", map[string]any{
		"address": " ", "latitude": 52.5, "longitude": 13.4,
	}, nil, http.StatusBadRequest)
	user.json(http.MethodPut, "/v1/location", map[string]any{
		"address": "Alexanderplatz 1, Berlin", "longitude": 13.4,
	}, nil, http.StatusBadRequest)
	user.json(http.MethodPut, "/v1/location", map[string]any{
		"address": "Alexanderplatz 1, Berlin", "latitude": 91, "longitude": 13.4,
	}, nil, http.StatusBadRequest)

	var account placeBody
	user.json(http.MethodPut, "/v1/location", map[string]any{
		"address": "Alexanderplatz 1, Berlin", "latitude": 52.5, "longitude": 13.4,
	}, &account, http.StatusOK)
	if account.Timezone != domain.DefaultTimezone || account.Latitude != 52.5 || account.Longitude != 13.4 {
		t.Fatalf("account place %+v", account)
	}
	var me struct {
		Location *placeBody `json:"location"`
	}
	user.json(http.MethodGet, "/v1/me", nil, &me, http.StatusOK)
	if me.Location == nil || me.Location.Address != account.Address || me.Location.Timezone != domain.DefaultTimezone {
		t.Fatalf("me %+v", me.Location)
	}

	dev1 := pairDevice(t, ts, user)
	devices := listDevices(t, user)
	first := findDevice(t, devices, dev1.id)
	if !samePlace(first.Location, account.Address, domain.DefaultTimezone) || !samePlace(first.Suggested, account.Address, domain.DefaultTimezone) {
		t.Fatalf("copied %+v", first)
	}
	if first.Orientation != "landscape" || first.Rotation != 0 || first.BottomEdge != "" {
		t.Fatalf("orientation %+v", first)
	}

	var groups []struct {
		ID string `json:"id"`
	}
	user.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	groupID := groups[0].ID
	const vienna = "Stephansplatz 1, Wien"
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/location", map[string]any{
		"address": vienna, "latitude": 48.2, "longitude": 16.4, "timezone": "Europe/Vienna",
	}, nil, http.StatusOK)

	first = findDevice(t, listDevices(t, user), dev1.id)
	if !samePlace(first.Location, account.Address, domain.DefaultTimezone) || !samePlace(first.Suggested, vienna, "Europe/Vienna") {
		t.Fatalf("suggestion changed the stored place: %+v", first)
	}

	dev2 := pairDevice(t, ts, user)
	second := findDevice(t, listDevices(t, user), dev2.id)
	if !samePlace(second.Location, vienna, "Europe/Vienna") || !samePlace(second.Suggested, vienna, "Europe/Vienna") {
		t.Fatalf("second device %+v", second)
	}

	var uploaded mediaBody
	user.upload("spot.png", pngBytes(t, 20, 10), &uploaded, http.StatusCreated)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 10}},
	}, nil, http.StatusOK)
	user.json(http.MethodPut, "/v1/groups/"+groupID+"/days/wed", map[string]any{
		"mode":  "own",
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 10}},
	}, nil, http.StatusOK)
	var lunch windowBody
	user.json(http.MethodPost, "/v1/groups/"+groupID+"/days/wed/windows", windowPayload("Mittag", "12:00", "13:00", uploaded.ID, 8), &lunch, http.StatusCreated)

	assertPlayback(t, dev1, "window", lunch.ID, domain.DefaultTimezone, 8)
	assertPlayback(t, dev2, "window", lunch.ID, "Europe/Vienna", 8)

	const ny = "America/New_York"
	var moved deviceView
	user.json(http.MethodPut, "/v1/devices/"+dev1.id+"/location", map[string]any{
		"address": "Times Square, New York", "latitude": 40.7, "longitude": -74, "timezone": ny,
	}, &moved, http.StatusOK)
	if !samePlace(moved.Location, "Times Square, New York", ny) || !samePlace(moved.Suggested, vienna, "Europe/Vienna") {
		t.Fatalf("device place %+v", moved)
	}
	assertPlayback(t, dev1, "day", "", ny, 10)

	setClock(srv, time.Date(2026, 11, 25, 18, 30, 0, 0, berlin))
	assertPlayback(t, dev1, "window", lunch.ID, ny, 8)

	user.json(http.MethodDelete, "/v1/devices/"+dev1.id+"/location", nil, nil, http.StatusNoContent)
	assertPlayback(t, dev1, "day", "", domain.DefaultTimezone, 10)
	setClock(srv, at)
	assertPlayback(t, dev1, "window", lunch.ID, domain.DefaultTimezone, 8)

	var bad struct {
		Error string `json:"error"`
	}
	user.json(http.MethodPut, "/v1/devices/"+dev1.id+"/location", map[string]any{
		"address": "Nirgendwo", "latitude": 1, "longitude": 2, "timezone": "Mars/Olympus",
	}, &bad, http.StatusBadRequest)
	if bad.Error != "Zeitzone ist unbekannt" {
		t.Fatal(bad.Error)
	}

	other := newUser(t, ts.URL)
	other.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "fremd-ort@example.de", "password": "geheimnis-1", "name": "Fremd",
	}, nil, http.StatusCreated)
	other.json(http.MethodPut, "/v1/devices/"+dev1.id+"/location", map[string]any{
		"address": "Fremd", "latitude": 1, "longitude": 2,
	}, nil, http.StatusNotFound)
	other.json(http.MethodPut, "/v1/devices/"+dev1.id+"/orientation", map[string]string{
		"orientation": "portrait", "bottom_edge": "left",
	}, nil, http.StatusNotFound)
	other.json(http.MethodPut, "/v1/groups/"+groupID+"/location", map[string]any{
		"address": "Fremd", "latitude": 1, "longitude": 2,
	}, nil, http.StatusNotFound)
}

func TestDeviceOrientation(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "dreh@example.de", "password": "geheimnis-1", "name": "Dreh",
	}, nil, http.StatusCreated)
	dev := pairDevice(t, ts, user)

	var turned deviceView
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/orientation", map[string]string{
		"orientation": "portrait", "bottom_edge": "left",
	}, &turned, http.StatusOK)
	if turned.Orientation != "portrait" || turned.Rotation != 90 || turned.BottomEdge != "left" {
		t.Fatalf("left %+v", turned)
	}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/orientation", map[string]string{
		"orientation": "portrait", "bottom_edge": "right",
	}, &turned, http.StatusOK)
	if turned.Orientation != "portrait" || turned.Rotation != 270 || turned.BottomEdge != "right" {
		t.Fatalf("right %+v", turned)
	}

	var bad struct {
		Error string `json:"error"`
	}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/orientation", map[string]string{
		"orientation": "landscape", "bottom_edge": "left",
	}, &bad, http.StatusBadRequest)
	if bad.Error != "Quer hat keine Kante unten" {
		t.Fatal(bad.Error)
	}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/orientation", map[string]string{
		"orientation": "portrait",
	}, &bad, http.StatusBadRequest)
	if bad.Error != "Bei Hochkant fehlt, welche Kante unten ist" {
		t.Fatal(bad.Error)
	}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/orientation", map[string]string{
		"orientation": "diagonal",
	}, &bad, http.StatusBadRequest)
	if bad.Error != "Ausrichtung ist ungültig" {
		t.Fatal(bad.Error)
	}

	var wide, tall mediaBody
	user.upload("quer.png", pngBytes(t, 60, 30), &wide, http.StatusCreated)
	user.upload("hoch.png", pngBytes(t, 30, 60), &tall, http.StatusCreated)
	if wide.HasPortrait || !tall.HasPortrait {
		t.Fatalf("wide %+v tall %+v", wide.HasPortrait, tall.HasPortrait)
	}
	var groups []groupBody
	user.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	user.json(http.MethodPut, "/v1/groups/"+groups[0].ID+"/loop", map[string]any{
		"items": []map[string]any{
			{"media_id": wide.ID, "duration_seconds": 10},
			{"media_id": tall.ID, "duration_seconds": 15},
		},
	}, nil, http.StatusOK)

	var editor map[string]any
	user.json(http.MethodGet, "/v1/groups/"+groups[0].ID+"/loop", nil, &editor, http.StatusOK)
	items, _ := editor["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("editor %+v", editor)
	}
	first, _ := items[0].(map[string]any)
	if _, ok := first["url"]; ok || first["landscape_url"] == "" {
		t.Fatalf("editor item %+v", first)
	}

	var playing playBody
	dev.json(http.MethodGet, "/v1/sync", nil, &playing, http.StatusOK)
	if playing.Orientation != "portrait" || playing.Rotation != 270 || playing.BottomEdge != "right" || playing.LoopSource != "standard" {
		t.Fatalf("sync %+v", playing)
	}
	if len(playing.Loop) != 2 ||
		playing.Loop[0].URL != "/v1/media/"+wide.ID+"/landscape" || playing.Loop[0].Fit != "contain" ||
		playing.Loop[1].URL != "/v1/media/"+tall.ID+"/portrait" || playing.Loop[1].Fit != "exact" {
		t.Fatalf("portrait playback %+v", playing.Loop)
	}

	turned = deviceView{}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/orientation", map[string]string{
		"orientation": "landscape", "bottom_edge": "top",
	}, &turned, http.StatusOK)
	if turned.Orientation != "landscape" || turned.Rotation != 180 || turned.BottomEdge != "top" {
		t.Fatalf("top %+v", turned)
	}
	playing = playBody{}
	dev.json(http.MethodGet, "/v1/sync", nil, &playing, http.StatusOK)
	if playing.Orientation != "landscape" || playing.Rotation != 180 || playing.BottomEdge != "top" {
		t.Fatalf("upside sync %+v", playing)
	}
	if len(playing.Loop) != 2 ||
		playing.Loop[0].URL != "/v1/media/"+wide.ID+"/landscape" || playing.Loop[0].Fit != "exact" ||
		playing.Loop[1].URL != "/v1/media/"+tall.ID+"/landscape" || playing.Loop[1].Fit != "exact" {
		t.Fatalf("upside playback %+v", playing.Loop)
	}

	turned = deviceView{}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/orientation", map[string]string{
		"orientation": "landscape",
	}, &turned, http.StatusOK)
	if turned.Orientation != "landscape" || turned.Rotation != 0 || turned.BottomEdge != "" {
		t.Fatalf("landscape %+v", turned)
	}
	playing = playBody{}
	dev.json(http.MethodGet, "/v1/sync", nil, &playing, http.StatusOK)
	if playing.Orientation != "landscape" || playing.Rotation != 0 || playing.BottomEdge != "" || len(playing.Loop) != 2 ||
		playing.Loop[0].URL != "/v1/media/"+wide.ID+"/landscape" || playing.Loop[0].Fit != "exact" ||
		playing.Loop[1].URL != "/v1/media/"+tall.ID+"/landscape" || playing.Loop[1].Fit != "exact" {
		t.Fatalf("landscape playback %+v %+v", playing, playing.Loop)
	}
}

func TestDeviceMargin(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "rand@example.de", "password": "geheimnis-1", "name": "Rand",
	}, nil, http.StatusCreated)
	dev := pairDevice(t, ts, user)

	var bad struct {
		Error string `json:"error"`
	}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/margin", map[string]string{
		"mode": "text",
	}, &bad, http.StatusBadRequest)
	if bad.Error != "Text für den Rand fehlt" {
		t.Fatal(bad.Error)
	}
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/margin", map[string]string{
		"mode": "qr", "text": "Karte",
	}, &bad, http.StatusBadRequest)
	if bad.Error != "Adresse für den QR-Code fehlt" {
		t.Fatal(bad.Error)
	}

	var saved deviceView
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/margin", map[string]string{
		"mode": "qr", "text": "  Mittagstisch  11–14 Uhr ", "url": "cafe.example/karte", "color": "#1F6B4A",
	}, &saved, http.StatusOK)
	if saved.MarginMode != "qr" || saved.MarginText != "Mittagstisch 11–14 Uhr" || saved.MarginURL != "https://cafe.example/karte" || saved.MarginColor != "#1f6b4a" {
		t.Fatalf("saved %+v", saved)
	}

	user.upload("hoch.png", pngBytes(t, 30, 60), nil, http.StatusCreated)
	var media []mediaBody
	user.json(http.MethodGet, "/v1/media", nil, &media, http.StatusOK)
	if len(media) != 1 {
		t.Fatalf("media %+v", media)
	}
	var groups []groupBody
	user.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	user.json(http.MethodPut, "/v1/groups/"+groups[0].ID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": media[0].ID, "duration_seconds": 10}},
	}, nil, http.StatusOK)

	var playing struct {
		Margin *struct {
			Mode  string `json:"mode"`
			Text  string `json:"text"`
			URL   string `json:"url"`
			Color string `json:"color"`
		} `json:"margin"`
		Loop []struct {
			SourceWidth  int `json:"source_width"`
			SourceHeight int `json:"source_height"`
		} `json:"loop"`
	}
	dev.json(http.MethodGet, "/v1/sync", nil, &playing, http.StatusOK)
	if playing.Margin == nil || playing.Margin.Mode != "qr" || playing.Margin.Text != "Mittagstisch 11–14 Uhr" || playing.Margin.URL != "https://cafe.example/karte" || playing.Margin.Color != "#1f6b4a" {
		t.Fatalf("sync margin %+v", playing.Margin)
	}
	if len(playing.Loop) != 1 || playing.Loop[0].SourceWidth != 30 || playing.Loop[0].SourceHeight != 60 {
		t.Fatalf("sync loop %+v", playing.Loop)
	}
}

func TestDeviceLogUpload(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "log@example.de", "password": "geheimnis-1", "name": "Log",
	}, nil, http.StatusCreated)
	dev := pairDevice(t, ts, user)

	var syncOff struct {
		LogUpload bool `json:"log_upload"`
	}
	dev.json(http.MethodGet, "/v1/sync", nil, &syncOff, http.StatusOK)
	if syncOff.LogUpload {
		t.Fatal("log upload should start off")
	}

	var denied struct {
		Error string `json:"error"`
	}
	dev.json(http.MethodPost, "/v1/logs", map[string]string{
		"reason": "player", "text": "bild fehlt",
	}, &denied, http.StatusForbidden)
	if denied.Error != "Log-Upload ist aus" {
		t.Fatal(denied.Error)
	}

	var saved deviceView
	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/logs", map[string]bool{"on": true}, &saved, http.StatusOK)
	if !saved.LogUpload {
		t.Fatalf("saved %+v", saved)
	}
	dev.json(http.MethodGet, "/v1/sync", nil, &syncOff, http.StatusOK)
	if !syncOff.LogUpload {
		t.Fatal("sync should offer log upload")
	}

	dev.json(http.MethodPost, "/v1/logs", map[string]string{
		"reason": "  player   fehlt  ", "text": "  bild a.png fehlt\n",
	}, nil, http.StatusNoContent)

	user.json(http.MethodPut, "/v1/devices/"+dev.id+"/logs", map[string]bool{"on": false}, &saved, http.StatusOK)
	if saved.LogUpload {
		t.Fatalf("still on %+v", saved)
	}
	dev.json(http.MethodPost, "/v1/logs", map[string]string{
		"reason": "player", "text": "noch ein fehler",
	}, &denied, http.StatusForbidden)
}

func setClock(srv *api.Server, at time.Time) {
	srv.SetClock(func() time.Time { return at })
}

func assertSync(t *testing.T, dev deviceClient, source, windowID string, seconds int) {
	t.Helper()
	assertPlayback(t, dev, source, windowID, domain.DefaultTimezone, seconds)
}

func assertPlayback(t *testing.T, dev deviceClient, source, windowID, timezone string, seconds int) {
	t.Helper()
	var body syncBody
	dev.json(http.MethodGet, "/v1/sync", nil, &body, http.StatusOK)
	if body.LoopSource != source || body.WindowID != windowID || body.Timezone != timezone {
		t.Fatalf("sync %+v", body)
	}
	if len(body.Loop) != 1 || body.Loop[0].DurationSeconds != seconds {
		t.Fatalf("loop %+v", body.Loop)
	}
}

func windowPayload(name, start, end, media string, seconds int) map[string]any {
	return map[string]any{
		"name":  name,
		"start": start,
		"end":   end,
		"items": []map[string]any{{"media_id": media, "duration_seconds": seconds}},
	}
}

func TestScreenSizeDoesNotSetOrientation(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "bild@example.de", "password": "geheimnis-1", "name": "Bild",
	}, nil, http.StatusCreated)
	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret}
	var hello struct {
		PairingCode  string `json:"pairing_code"`
		Orientation  string `json:"orientation"`
		ScreenWidth  int    `json:"screen_width"`
		ScreenHeight int    `json:"screen_height"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]any{
		"id": id, "secret": secret, "width": 1080, "height": 1920,
	}, &hello, http.StatusOK)
	if hello.Orientation != "landscape" || hello.ScreenWidth != 1080 || hello.ScreenHeight != 1920 {
		t.Fatalf("hello %+v", hello)
	}
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": hello.PairingCode}, nil, http.StatusOK)

	dev.width = 2560
	dev.height = 1440
	dev.json(http.MethodGet, "/v1/sync", nil, &struct{}{}, http.StatusOK)
	found := findDevice(t, listDevices(t, user), id)
	if found.Orientation != "landscape" || found.Rotation != 0 || found.ScreenWidth != 2560 || found.ScreenHeight != 1440 {
		t.Fatalf("device %+v", found)
	}
}

func TestUploadMatchesScreen(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "bildschirm@example.de", "password": "geheimnis-1", "name": "Bildschirm",
	}, nil, http.StatusCreated)
	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret, width: 1280, height: 720}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]any{
		"id": id, "secret": secret, "width": 1280, "height": 720,
	}, &hello, http.StatusOK)
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": hello.PairingCode}, nil, http.StatusOK)

	var uploaded mediaBody
	user.upload("gross.png", pngBytes(t, 400, 200), &uploaded, http.StatusCreated)
	landscape := dev.bytes(http.MethodGet, "/v1/media/"+uploaded.ID+"/landscape", http.StatusOK)
	img := decodePNG(t, landscape)
	if img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 720 {
		t.Fatalf("landscape %v", img.Bounds())
	}
}

func TestRegisterValidation(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "cafe@example.de", "password": "kurz", "name": "Café",
	}, nil, http.StatusBadRequest)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "keine-mail", "password": "geheimnis-1", "name": "Café",
	}, nil, http.StatusBadRequest)
	user.json(http.MethodPost, "/v1/devices/hello", map[string]string{
		"id": "keine-uuid", "secret": testSecret(t),
	}, nil, http.StatusBadRequest)
}

type accountBody struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
	Title string `json:"title"`
}

type groupBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func TestDeviceUpdateOffer(t *testing.T) {
	t.Parallel()
	ts, _, dir := startServer(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "update@example.de", "password": "geheimnis-1", "name": "Update",
	}, nil, http.StatusCreated)

	const running = "1.0"
	const offered = "1.1"
	const built = "2026-12-15T20:15:03+01:00"
	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret, built: built}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]any{
		"id": id, "secret": secret, "version": running, "board": "pi5", "built": built,
	}, &hello, http.StatusOK)
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": hello.PairingCode}, nil, http.StatusOK)
	found := findDevice(t, listDevices(t, user), id)
	if found.SoftwareVersion != running || found.Board != "pi5" || found.SoftwareBuilt != built {
		t.Fatalf("gemeldeter stand %+v", found)
	}

	var sync map[string]any
	dev.json(http.MethodGet, "/v1/sync", nil, &sync, http.StatusOK)
	if _, ok := sync["update"]; ok {
		t.Fatalf("ohne angebot %+v", sync["update"])
	}

	writeOffer(t, dir, "pi5", offered, "geraet "+id+"\n")
	dev.json(http.MethodGet, "/v1/sync", nil, &sync, http.StatusOK)
	offer := updateObject(t, sync)
	if offer["version"] != offered || offer["board"] != "pi5" || offer["immediate"] != false {
		t.Fatalf("angebot %+v", offer)
	}
	pkgURL, _ := offer["url"].(string)
	sigURL, _ := offer["signature_url"].(string)
	if pkgURL != "/v1/updates/"+offered+"/pi5" || sigURL != pkgURL+"/signature" {
		t.Fatalf("adressen %+v", offer)
	}
	if string(dev.bytes(http.MethodGet, pkgURL, http.StatusOK)) != "paket" {
		t.Fatal("paket")
	}
	if string(dev.bytes(http.MethodGet, sigURL, http.StatusOK)) != "sig" {
		t.Fatal("signatur")
	}

	otherID, otherSecret := testDevice(t)
	other := deviceClient{t: t, base: ts.URL, id: otherID, secret: otherSecret, version: running, board: "pi5"}
	other.json(http.MethodPost, "/v1/devices/hello", map[string]string{
		"id": otherID, "secret": otherSecret,
	}, nil, http.StatusOK)
	var otherSync map[string]any
	other.json(http.MethodGet, "/v1/sync", nil, &otherSync, http.StatusOK)
	if _, ok := otherSync["update"]; ok {
		t.Fatalf("anderes gerät %+v", otherSync["update"])
	}
	other.bytes(http.MethodGet, pkgURL, http.StatusNotFound)
	resp, err := http.Get(ts.URL + pkgURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ohne anmeldung %d", resp.StatusCode)
	}

	dev.version = "kein-stand"
	dev.json(http.MethodGet, "/v1/sync", nil, &sync, http.StatusOK)
	if updateObject(t, sync)["version"] != offered {
		t.Fatal("ungültige version")
	}
	found = findDevice(t, listDevices(t, user), id)
	if found.SoftwareVersion != running || found.SoftwareBuilt != built {
		t.Fatalf("stand überschrieben %+v", found)
	}
	dev.built = "gestern"
	dev.json(http.MethodGet, "/v1/sync", nil, &sync, http.StatusOK)
	found = findDevice(t, listDevices(t, user), id)
	if found.SoftwareBuilt != built {
		t.Fatalf("zeitpunkt überschrieben %+v", found)
	}
	const newer = "2026-12-16T09:00:00+01:00"
	dev.built = newer
	dev.json(http.MethodGet, "/v1/sync", nil, &sync, http.StatusOK)
	found = findDevice(t, listDevices(t, user), id)
	if found.SoftwareBuilt != newer {
		t.Fatalf("neuer zeitpunkt %+v", found)
	}

	dev.version = offered
	sync = map[string]any{}
	dev.json(http.MethodGet, "/v1/sync", nil, &sync, http.StatusOK)
	if _, ok := sync["update"]; ok {
		t.Fatalf("bereits dieser stand %+v", sync["update"])
	}

	writeOffer(t, dir, "pi5", offered, "alle\nsofort\n")
	other.json(http.MethodGet, "/v1/sync", nil, &otherSync, http.StatusOK)
	if updateObject(t, otherSync)["immediate"] != true {
		t.Fatalf("sofort %+v", otherSync["update"])
	}

	fourthID, fourthSecret := testDevice(t)
	pi4 := deviceClient{t: t, base: ts.URL, id: fourthID, secret: fourthSecret, version: running, board: "pi4"}
	pi4.json(http.MethodPost, "/v1/devices/hello", map[string]string{
		"id": fourthID, "secret": fourthSecret,
	}, nil, http.StatusOK)
	var pi4Sync map[string]any
	pi4.json(http.MethodGet, "/v1/sync", nil, &pi4Sync, http.StatusOK)
	if _, ok := pi4Sync["update"]; ok {
		t.Fatalf("pi4 %+v", pi4Sync["update"])
	}
}

func updateObject(t *testing.T, sync map[string]any) map[string]any {
	t.Helper()
	offer, ok := sync["update"].(map[string]any)
	if !ok {
		t.Fatalf("update fehlt: %+v", sync)
	}
	return offer
}

func writeOffer(t *testing.T, dir, board, version, audience string) {
	t.Helper()
	updates := filepath.Join(dir, "updates")
	if err := os.MkdirAll(updates, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "screeno-" + version + "-" + board + "-update.img.zst"
	if err := os.WriteFile(filepath.Join(updates, name), []byte("paket"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(updates, name+".sig"), []byte("sig"), 0o644); err != nil {
		t.Fatal(err)
	}
	text := "stand " + version + "\n" + audience
	if err := os.WriteFile(filepath.Join(updates, board+".angebot"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceName(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "name@example.de", "password": "geheimnis-1", "name": "Name",
	}, nil, http.StatusCreated)

	old := pairDevice(t, ts, user)
	var named deviceView
	user.json(http.MethodPut, "/v1/devices/"+old.id+"/name", map[string]string{
		"name": "  Theke   links ",
	}, &named, http.StatusOK)
	if named.Name != "Theke links" || named.ID != old.id {
		t.Fatalf("named %+v", named)
	}
	user.json(http.MethodPut, "/v1/devices/"+old.id+"/name", map[string]string{
		"name": "theke links",
	}, &named, http.StatusOK)
	if named.Name != "theke links" {
		t.Fatalf("case %+v", named)
	}
	user.json(http.MethodPut, "/v1/devices/"+old.id+"/name", map[string]string{"name": " "}, &named, http.StatusOK)
	if named.Name != "" {
		t.Fatalf("cleared %+v", named)
	}

	var window struct {
		ID string `json:"id"`
	}
	user.json(http.MethodPost, "/v1/groups", map[string]string{"name": "Fenster"}, &window, http.StatusCreated)
	user.json(http.MethodPut, "/v1/devices/"+old.id+"/group", map[string]string{"group_id": window.ID}, nil, http.StatusNoContent)
	user.json(http.MethodPut, "/v1/devices/"+old.id+"/orientation", map[string]string{
		"orientation": "portrait", "bottom_edge": "left",
	}, nil, http.StatusOK)
	user.json(http.MethodPut, "/v1/devices/"+old.id+"/location", map[string]any{
		"address": "Theke, Berlin", "latitude": 52.5, "longitude": 13.4, "timezone": "Europe/Berlin",
	}, nil, http.StatusOK)
	user.json(http.MethodPut, "/v1/devices/"+old.id+"/name", map[string]string{"name": "Theke"}, nil, http.StatusOK)

	freshID, freshSecret := testDevice(t)
	fresh := deviceClient{
		t: t, base: ts.URL, id: freshID, secret: freshSecret,
		width: 1920, height: 1080, version: "1.2", board: "pi5",
	}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	fresh.json(http.MethodPost, "/v1/devices/hello", map[string]any{
		"id": freshID, "secret": freshSecret, "width": 1920, "height": 1080, "version": "1.2", "board": "pi5",
	}, &hello, http.StatusOK)
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": hello.PairingCode}, nil, http.StatusOK)

	var clash struct {
		Error string `json:"error"`
	}
	user.json(http.MethodPut, "/v1/devices/"+freshID+"/name", map[string]string{"name": "theke"}, &clash, http.StatusConflict)
	if !strings.Contains(clash.Error, "zuordnen") {
		t.Fatal(clash.Error)
	}
	user.json(http.MethodPut, "/v1/devices/"+freshID+"/name", map[string]string{
		"name": strings.Repeat("a", 121),
	}, &clash, http.StatusBadRequest)
	if clash.Error != "Name ist zu lang" {
		t.Fatal(clash.Error)
	}

	var adopted deviceView
	user.json(http.MethodPost, "/v1/devices/"+freshID+"/adopt", map[string]string{"from_id": old.id}, &adopted, http.StatusOK)
	if adopted.Name != "Theke" || adopted.ID != freshID || adopted.GroupID != window.ID {
		t.Fatalf("adopted %+v", adopted)
	}
	if adopted.Orientation != "portrait" || adopted.BottomEdge != "left" || adopted.ScreenWidth != 1920 || adopted.ScreenHeight != 1080 {
		t.Fatalf("hardware %+v", adopted)
	}
	if adopted.SoftwareVersion != "1.2" || adopted.Board != "pi5" {
		t.Fatalf("software %+v", adopted)
	}
	if !samePlace(adopted.Location, "Theke, Berlin", "Europe/Berlin") {
		t.Fatalf("place %+v", adopted.Location)
	}
	left := listDevices(t, user)
	if len(left) != 1 || left[0].ID != freshID || left[0].Name != "Theke" {
		t.Fatalf("left %+v", left)
	}

	user.json(http.MethodPost, "/v1/devices/"+freshID+"/adopt", map[string]string{"from_id": freshID}, nil, http.StatusBadRequest)
	user.json(http.MethodPost, "/v1/devices/"+freshID+"/adopt", map[string]string{"from_id": old.id}, nil, http.StatusNotFound)

	other := newUser(t, ts.URL)
	other.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "fremd-name@example.de", "password": "geheimnis-1", "name": "Fremd",
	}, nil, http.StatusCreated)
	other.json(http.MethodDelete, "/v1/devices/"+freshID, nil, nil, http.StatusNotFound)
	other.json(http.MethodPut, "/v1/devices/"+freshID+"/name", map[string]string{"name": "Fremd"}, nil, http.StatusNotFound)

	user.json(http.MethodDelete, "/v1/devices/"+freshID, nil, nil, http.StatusNoContent)
	if len(listDevices(t, user)) != 0 {
		t.Fatal("still listed")
	}
	if postHello(t, ts.URL, freshID, freshSecret) != http.StatusOK {
		t.Fatal("hello after delete")
	}
	var again struct {
		Paired bool `json:"paired"`
	}
	fresh.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": freshID, "secret": freshSecret}, &again, http.StatusOK)
	if again.Paired || len(listDevices(t, user)) != 0 {
		t.Fatal("deleted device stayed on the account")
	}
}

func TestDeleteCustomer(t *testing.T) {
	t.Parallel()
	ts, _, dir := startServer(t)
	user := newUser(t, ts.URL)
	var me struct {
		ID string `json:"id"`
	}
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "weg@example.de", "password": "geheimnis-1", "name": "Weg",
	}, &me, http.StatusCreated)

	dev := pairDevice(t, ts, user)
	var uploaded mediaBody
	user.upload("theke.png", pngBytes(t, 20, 10), &uploaded, http.StatusCreated)
	var groups []struct {
		ID string `json:"id"`
	}
	user.json(http.MethodGet, "/v1/groups", nil, &groups, http.StatusOK)
	user.json(http.MethodPut, "/v1/groups/"+groups[0].ID+"/loop", map[string]any{
		"items": []map[string]any{{"media_id": uploaded.ID, "duration_seconds": 8}},
	}, nil, http.StatusOK)
	files, err := filepath.Glob(filepath.Join(dir, "media", me.ID, "*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("bilder %v %v", files, err)
	}

	other := newUser(t, ts.URL)
	var kept struct {
		ID string `json:"id"`
	}
	other.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "bleibt@example.de", "password": "geheimnis-1", "name": "Bleibt",
	}, &kept, http.StatusCreated)
	var otherImage mediaBody
	other.upload("bleibt.png", pngBytes(t, 20, 10), &otherImage, http.StatusCreated)

	user.json(http.MethodDelete, "/v1/me", nil, nil, http.StatusNoContent)
	if _, err := os.Stat(filepath.Join(dir, "media", me.ID)); !os.IsNotExist(err) {
		t.Fatalf("ordner noch da: %v", err)
	}
	keptFiles, err := filepath.Glob(filepath.Join(dir, "media", kept.ID, "*"))
	if err != nil || len(keptFiles) == 0 {
		t.Fatalf("fremde bilder %v %v", keptFiles, err)
	}

	var gone map[string]string
	user.json(http.MethodPost, "/v1/sessions", map[string]string{
		"email": "weg@example.de", "password": "geheimnis-1",
	}, &gone, http.StatusUnauthorized)
	var hello struct {
		Paired bool `json:"paired"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": dev.id, "secret": dev.secret}, &hello, http.StatusOK)
	if hello.Paired {
		t.Fatal("gerät blieb gekoppelt")
	}
	var still struct {
		ID string `json:"id"`
	}
	other.json(http.MethodGet, "/v1/me", nil, &still, http.StatusOK)
	if still.ID != kept.ID {
		t.Fatalf("anderes konto %+v", still)
	}
}

type pairBody struct {
	DeviceID string `json:"device_id"`
	GroupID  string `json:"group_id"`
}

type deviceBody struct {
	ID      string `json:"id"`
	GroupID string `json:"group_id"`
}

type placeBody struct {
	Address   string  `json:"address"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Timezone  string  `json:"timezone"`
}

type deviceView struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	GroupID         string     `json:"group_id"`
	Orientation     string     `json:"orientation"`
	Rotation        int        `json:"rotation_degrees"`
	BottomEdge      string     `json:"bottom_edge"`
	ScreenWidth     int        `json:"screen_width"`
	ScreenHeight    int        `json:"screen_height"`
	SoftwareVersion string     `json:"software_version"`
	Board           string     `json:"board"`
	SoftwareBuilt   string     `json:"software_built"`
	DiskFree        *int64     `json:"disk_free_bytes"`
	DiskTotal       *int64     `json:"disk_total_bytes"`
	ImageCount      *int64     `json:"image_count"`
	VideoCount      *int64     `json:"video_count"`
	Location        *placeBody `json:"location"`
	Suggested       *placeBody `json:"suggested_location"`
	MarginMode      string     `json:"margin_mode"`
	MarginText      string     `json:"margin_text"`
	MarginURL       string     `json:"margin_url"`
	MarginColor     string     `json:"margin_color"`
	LogUpload       bool       `json:"log_upload"`
}

type playBody struct {
	Orientation string `json:"orientation"`
	Rotation    int    `json:"rotation_degrees"`
	BottomEdge  string `json:"bottom_edge"`
	LoopSource  string `json:"loop_source"`
	Loop        []struct {
		URL string `json:"url"`
		Fit string `json:"fit"`
	} `json:"loop"`
}

type mediaBody struct {
	ID           string  `json:"id"`
	SourceWidth  int     `json:"source_width"`
	SourceHeight int     `json:"source_height"`
	HasPortrait  bool    `json:"has_portrait"`
	LandscapeURL string  `json:"landscape_url"`
	PortraitURL  *string `json:"portrait_url"`
}

type loopBody struct {
	GroupID string `json:"group_id"`
	Items   []struct {
		Position        int     `json:"position"`
		MediaID         string  `json:"media_id"`
		DurationSeconds int     `json:"duration_seconds"`
		PortraitURL     *string `json:"portrait_url"`
	} `json:"items"`
}

type windowBody struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Weekday string `json:"weekday"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Items   []struct {
		DurationSeconds int `json:"duration_seconds"`
	} `json:"items"`
}

type syncBody struct {
	LoopSource string `json:"loop_source"`
	WindowID   string `json:"window_id"`
	Timezone   string `json:"timezone"`
	Loop       []struct {
		DurationSeconds int `json:"duration_seconds"`
	} `json:"loop"`
}

type userClient struct {
	t           *testing.T
	base        string
	http        *http.Client
	skipConfirm bool
}

func newUser(t *testing.T, base string) *userClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &userClient{t: t, base: base, http: &http.Client{Jar: jar}}
}

func (u *userClient) finishSignup(email, password string) {
	u.t.Helper()
	token := confirmToken(u.t, u.base, email)
	u.do(http.MethodPost, "/v1/confirmations", map[string]string{"token": token}, http.StatusOK)
	u.do(http.MethodPost, "/v1/sessions", map[string]string{"email": email, "password": password}, http.StatusOK)
}

func (u *userClient) json(method, p string, in any, out any, status int) {
	u.t.Helper()
	body := u.do(method, p, in, status)
	if !u.skipConfirm && method == http.MethodPost && p == "/v1/accounts" && status == http.StatusCreated {
		if creds, ok := in.(map[string]string); ok {
			u.finishSignup(creds["email"], creds["password"])
		}
	}
	if out == nil {
		return
	}
	if len(bytes.TrimSpace(body)) == 0 {
		u.t.Fatalf("%s %s: empty body", method, p)
	}
	if err := json.Unmarshal(body, out); err != nil {
		u.t.Fatalf("%s %s: %v body %s", method, p, err, body)
	}
}

func (u *userClient) bytes(method, p string, status int) []byte {
	u.t.Helper()
	return u.do(method, p, nil, status)
}

func (u *userClient) do(method, p string, in any, status int) []byte {
	u.t.Helper()
	var r io.Reader
	if in != nil {
		r = bytes.NewReader(mustJSON(u.t, in))
	}
	req, err := http.NewRequest(method, u.base+p, r)
	if err != nil {
		u.t.Fatal(err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := u.http.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		u.t.Fatal(err)
	}
	if resp.StatusCode != status {
		u.t.Fatalf("%s %s: status %d want %d: %s", method, p, resp.StatusCode, status, b)
	}
	return b
}

func (u *userClient) upload(name string, data []byte, out any, status int) {
	u.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		u.t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		u.t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		u.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, u.base+"/v1/media", &buf)
	if err != nil {
		u.t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := u.http.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		u.t.Fatal(err)
	}
	if resp.StatusCode != status {
		u.t.Fatalf("upload: status %d want %d: %s", resp.StatusCode, status, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			u.t.Fatalf("upload json: %v body %s", err, b)
		}
	}
}

type deviceClient struct {
	t       *testing.T
	base    string
	id      string
	secret  string
	width   int
	height  int
	version string
	board   string
	built   string
	free    string
	total   string
	images  string
	videos  string
}

func (d deviceClient) json(method, p string, in any, out any, status int) {
	d.t.Helper()
	body := d.do(method, p, in, status)
	if out == nil || len(bytes.TrimSpace(body)) == 0 {
		return
	}
	if err := json.Unmarshal(body, out); err != nil {
		d.t.Fatalf("%s %s: %v body %s", method, p, err, body)
	}
}

func (d deviceClient) bytes(method, p string, status int) []byte {
	d.t.Helper()
	return d.do(method, p, nil, status)
}

func (d deviceClient) do(method, p string, in any, status int) []byte {
	d.t.Helper()
	var r io.Reader
	if in != nil {
		r = bytes.NewReader(mustJSON(d.t, in))
	}
	req, err := http.NewRequest(method, d.base+p, r)
	if err != nil {
		d.t.Fatal(err)
	}
	req.Header.Set("X-Device-Id", d.id)
	req.Header.Set("X-Device-Secret", d.secret)
	if d.width > 0 && d.height > 0 {
		req.Header.Set("X-Screen-Width", strconv.Itoa(d.width))
		req.Header.Set("X-Screen-Height", strconv.Itoa(d.height))
	}
	if d.version != "" {
		req.Header.Set("X-Screeno-Version", d.version)
	}
	if d.board != "" {
		req.Header.Set("X-Screeno-Board", d.board)
	}
	if d.built != "" {
		req.Header.Set("X-Screeno-Built", d.built)
	}
	if d.free != "" {
		req.Header.Set("X-Screeno-Free", d.free)
	}
	if d.total != "" {
		req.Header.Set("X-Screeno-Total", d.total)
	}
	if d.images != "" {
		req.Header.Set("X-Screeno-Images", d.images)
	}
	if d.videos != "" {
		req.Header.Set("X-Screeno-Videos", d.videos)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		d.t.Fatal(err)
	}
	if resp.StatusCode != status {
		d.t.Fatalf("%s %s: status %d want %d: %s", method, p, resp.StatusCode, status, b)
	}
	return b
}

func start(t *testing.T) *httptest.Server {
	t.Helper()
	ts, _, _ := startServer(t)
	return ts
}

type capturedMail struct {
	To, Subject, Body string
}

type captureMailer struct {
	mu   sync.Mutex
	msgs []capturedMail
}

func (c *captureMailer) Ready() bool { return true }

func (c *captureMailer) Send(to, subject, body string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, capturedMail{To: to, Subject: subject, Body: body})
	return nil
}

func (c *captureMailer) lastTo(email string) capturedMail {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.msgs) - 1; i >= 0; i-- {
		if c.msgs[i].To == email {
			return c.msgs[i]
		}
	}
	return capturedMail{}
}

var testMailers sync.Map

func startServer(t *testing.T) (*httptest.Server, *api.Server, string) {
	t.Helper()
	return startServerMail(t, true)
}

func startServerMail(t *testing.T, capture bool) (*httptest.Server, *api.Server, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := api.New(st, dir)
	if capture {
		mailer := &captureMailer{}
		srv.SetMailer(mailer)
		ts := httptest.NewServer(srv.Handler())
		srv.SetPublicURL(ts.URL)
		testMailers.Store(ts.URL, mailer)
		t.Cleanup(func() {
			ts.Close()
			testMailers.Delete(ts.URL)
		})
		return ts, srv, dir
	}
	ts := httptest.NewServer(srv.Handler())
	srv.SetPublicURL(ts.URL)
	t.Cleanup(ts.Close)
	return ts, srv, dir
}

func confirmToken(t *testing.T, base, email string) string {
	t.Helper()
	raw, ok := testMailers.Load(base)
	if !ok {
		t.Fatal("kein Test-Mailer")
	}
	msg := raw.(*captureMailer).lastTo(email)
	const mark = "token="
	i := strings.Index(msg.Body, mark)
	if i < 0 {
		t.Fatalf("keine Bestätigungsmail für %s: %q", email, msg.Body)
	}
	token := msg.Body[i+len(mark):]
	if n := strings.IndexAny(token, "\r\n "); n >= 0 {
		token = token[:n]
	}
	if token == "" {
		t.Fatalf("leeres Token in %q", msg.Body)
	}
	return token
}

func postHello(t *testing.T, base, id, secret string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/devices/hello", bytes.NewReader(mustJSON(t, map[string]string{
		"id": id, "secret": secret,
	})))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func pairDevice(t *testing.T, ts *httptest.Server, user *userClient) deviceClient {
	t.Helper()
	id, secret := testDevice(t)
	dev := deviceClient{t: t, base: ts.URL, id: id, secret: secret}
	var hello struct {
		PairingCode string `json:"pairing_code"`
	}
	dev.json(http.MethodPost, "/v1/devices/hello", map[string]string{"id": id, "secret": secret}, &hello, http.StatusOK)
	user.json(http.MethodPost, "/v1/pairings", map[string]string{"code": hello.PairingCode}, nil, http.StatusOK)
	return dev
}

func listDevices(t *testing.T, user *userClient) []deviceView {
	t.Helper()
	var devices []deviceView
	user.json(http.MethodGet, "/v1/devices", nil, &devices, http.StatusOK)
	return devices
}

func findDevice(t *testing.T, devices []deviceView, id string) deviceView {
	t.Helper()
	for _, dev := range devices {
		if dev.ID == id {
			return dev
		}
	}
	t.Fatalf("device %s missing", id)
	return deviceView{}
}

func samePlace(p *placeBody, address, timezone string) bool {
	return p != nil && p.Address == address && p.Timezone == timezone
}

func testDevice(t *testing.T) (string, string) {
	t.Helper()
	return testUUID(t), testSecret(t)
}

func testUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func testSecret(t *testing.T) string {
	t.Helper()
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodePNG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func assertRed(t *testing.T, img image.Image, x, y int) {
	t.Helper()
	c := colorAt(img, x, y)
	if c.R < 250 || c.G > 5 || c.B > 5 {
		t.Fatalf("pixel %d,%d = %+v, want red", x, y, c)
	}
}

func assertBlack(t *testing.T, img image.Image, x, y int) {
	t.Helper()
	c := colorAt(img, x, y)
	if c.R > 5 || c.G > 5 || c.B > 5 || c.A < 250 {
		t.Fatalf("pixel %d,%d = %+v, want black", x, y, c)
	}
}

func colorAt(img image.Image, x, y int) color.RGBA {
	r, g, b, a := img.At(x, y).RGBA()
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
}

func TestSyncKeepsCardUse(t *testing.T) {
	t.Parallel()
	ts := start(t)
	user := newUser(t, ts.URL)
	user.json(http.MethodPost, "/v1/accounts", map[string]string{
		"email": "karte@example.de", "password": "geheimnis-1", "name": "Karte",
	}, nil, http.StatusCreated)
	dev := pairDevice(t, ts, user)
	before := findDevice(t, listDevices(t, user), dev.id)
	if before.DiskFree != nil || before.ImageCount != nil {
		t.Fatalf("vorher %+v", before)
	}

	dev.free = "abc"
	dev.total = "-4"
	dev.images = "2"
	dev.videos = "1"
	dev.json(http.MethodGet, "/v1/sync", nil, &struct{}{}, http.StatusOK)
	mid := findDevice(t, listDevices(t, user), dev.id)
	if mid.DiskFree != nil || mid.DiskTotal != nil || !sameCount(mid.ImageCount, 2) || !sameCount(mid.VideoCount, 1) {
		t.Fatalf("nach muell %+v", mid)
	}

	dev.free = "100"
	dev.total = "200"
	dev.images = ""
	dev.videos = ""
	dev.json(http.MethodGet, "/v1/sync", nil, &struct{}{}, http.StatusOK)
	after := findDevice(t, listDevices(t, user), dev.id)
	if !sameCount(after.DiskFree, 100) || !sameCount(after.DiskTotal, 200) || !sameCount(after.ImageCount, 2) || !sameCount(after.VideoCount, 1) {
		t.Fatalf("bleibt %+v", after)
	}
}

func sameCount(got *int64, want int64) bool {
	return got != nil && *got == want
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
