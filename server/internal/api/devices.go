package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"screeno/server/internal/display"
	"screeno/server/internal/domain"
	"screeno/server/internal/pair"
	"screeno/server/internal/place"
	"screeno/server/internal/schedule"
	"screeno/server/internal/store"
	"screeno/server/internal/totp"
)

func (s *Server) hello(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Secret  string `json:"secret"`
		Width   int    `json:"width"`
		Height  int    `json:"height"`
		Version string `json:"version"`
		Board   string `json:"board"`
		Built   string `json:"built"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	id, ok := canonicalUUID(body.ID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "Geräte-ID ist keine UUID")
		return
	}
	secret, _, err := totp.CanonicalSecret(body.Secret)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Geheimnis ungültig")
		return
	}
	dev, err := s.store.Announce(r.Context(), id, secret, s.now())
	if errors.Is(err, store.ErrSecretMismatch) {
		writeErr(w, http.StatusUnauthorized, "Geheimnis stimmt nicht")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	dev, err = s.noteScreen(r, dev, body.Width, body.Height)
	if err != nil {
		internal(w, err)
		return
	}
	dev, err = s.noteSoftware(r, dev, body.Version, body.Board, body.Built)
	if err != nil {
		internal(w, err)
		return
	}
	dev, err = s.noteCard(r, dev)
	if err != nil {
		internal(w, err)
		return
	}
	state := s.deviceState(dev)
	s.attachUpdate(dev, state)
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) sync(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authenticateDevice(w, r)
	if !ok {
		return
	}
	var err error
	dev, err = s.noteScreen(r, dev, 0, 0)
	if err != nil {
		internal(w, err)
		return
	}
	dev, err = s.noteSoftware(r, dev, "", "", "")
	if err != nil {
		internal(w, err)
		return
	}
	dev, err = s.noteCard(r, dev)
	if err != nil {
		internal(w, err)
		return
	}
	state := s.deviceState(dev)
	if dev.AccountID != "" {
		orient, loc := playbackOf(dev)
		state["timezone"] = loc.String()
		if err := s.activeLoop(r, dev.AccountID, dev.GroupID, orient, loc, state); err != nil {
			internal(w, err)
			return
		}
	}
	s.attachUpdate(dev, state)
	writeJSON(w, http.StatusOK, state)
}

func playbackOf(dev store.Device) (string, *time.Location) {
	orient, _, _, err := display.Normalize(dev.Orientation, dev.BottomEdge)
	if err != nil {
		orient = display.Landscape
	}
	loc := schedule.Berlin()
	if dev.Place.Set {
		if loaded, err := time.LoadLocation(dev.Place.Timezone); err == nil {
			loc = loaded
		}
	}
	return orient, loc
}

func (s *Server) activeLoop(r *http.Request, accountID, groupID, orientation string, loc *time.Location, state map[string]any) error {
	sch, err := s.store.Schedule(r.Context(), accountID, groupID)
	if err != nil {
		return err
	}
	now := playingNow(sch, s.now(), loc)
	state["loop_source"] = now.source
	state["loop"] = rowsToPlayback(now.rows, orientation)
	state["schedule"] = playbackSchedule(sch, orientation)
	if now.windowID != "" {
		state["window_id"] = now.windowID
	}
	if now.periodID != "" {
		state["period_id"] = now.periodID
	}
	return nil
}

func (s *Server) pair(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	if acc.Role == store.RoleAdmin {
		writeErr(w, http.StatusForbidden, "Geräte werden einem Kundenkonto zugeordnet")
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	dev, err := s.pairInto(r.Context(), acc.ID, body.Code)
	if err != nil {
		if !writePairErr(w, err) {
			internal(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"device_id": dev.ID,
		"group_id":  dev.GroupID,
	})
}

func (s *Server) pairInto(ctx context.Context, accountID, code string) (store.Device, error) {
	now := s.now()
	waiting, err := s.store.UnpairedSince(ctx, now.Add(-totp.Freshness))
	if err != nil {
		return store.Device{}, err
	}
	var cands []pair.Candidate
	for _, dev := range waiting {
		raw, err := totp.Decode(dev.Secret)
		if err != nil {
			continue
		}
		cands = append(cands, pair.Candidate{ID: dev.ID, Secret: raw})
	}
	id, err := pair.Match(cands, cleanCode(code), now)
	if err != nil {
		return store.Device{}, err
	}
	group, err := s.store.DefaultGroup(ctx, accountID)
	if err != nil {
		return store.Device{}, err
	}
	return s.store.Pair(ctx, id, accountID, group.ID, now)
}

func writePairErr(w http.ResponseWriter, err error) bool {
	code, msg, ok := pairFailure(err)
	if !ok {
		return false
	}
	writeErr(w, code, msg)
	return true
}

func pairFailure(err error) (int, string, bool) {
	switch {
	case errors.Is(err, pair.ErrBadCode):
		return http.StatusBadRequest, "Code muss aus sechs Ziffern bestehen", true
	case errors.Is(err, pair.ErrNone):
		return http.StatusNotFound, "Kein wartendes Gerät zu diesem Code", true
	case errors.Is(err, pair.ErrAmbiguous):
		return http.StatusConflict, "Code trifft gerade auf mehrere Geräte zu. Bitte kurz warten und es erneut versuchen", true
	case errors.Is(err, store.ErrGone):
		return http.StatusConflict, "Gerät wurde gerade gekoppelt", true
	default:
		return 0, "", false
	}
}

func cleanCode(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '\u00a0':
			return -1
		default:
			return r
		}
	}, s)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	devs, err := s.store.Devices(r.Context(), acc.ID)
	if err != nil {
		internal(w, err)
		return
	}
	groups, err := s.store.Groups(r.Context(), acc.ID)
	if err != nil {
		internal(w, err)
		return
	}
	out := make([]map[string]any, 0, len(devs))
	for _, dev := range devs {
		out = append(out, deviceJSON(dev, suggestionFor(acc.Place, groups, dev.GroupID)))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) assignGroup(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	var body struct {
		GroupID string `json:"group_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	deviceID := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if _, ok := canonicalUUID(deviceID); !ok || !validID(body.GroupID) {
		writeErr(w, http.StatusBadRequest, "Ungültige Eingabe")
		return
	}
	err := s.store.AssignGroup(r.Context(), acc.ID, deviceID, body.GroupID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Gerät oder Gruppe nicht gefunden")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putMargin(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode  string `json:"mode"`
		Text  string `json:"text"`
		URL   string `json:"url"`
		Color string `json:"color"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	mode, text, rawURL, color, msg := cleanMargin(body.Mode, body.Text, body.URL, body.Color)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.store.SetDeviceMargin(r.Context(), acc.ID, deviceID, mode, text, rawURL, color); err != nil {
		if !writeDeviceErr(w, err) {
			internal(w, err)
		}
		return
	}
	s.writeDevice(w, r, acc, deviceID)
}

func (s *Server) putLogUpload(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	var body struct {
		On bool `json:"on"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SetDeviceLogUpload(r.Context(), acc.ID, deviceID, body.On); err != nil {
		if !writeDeviceErr(w, err) {
			internal(w, err)
		}
		return
	}
	s.writeDevice(w, r, acc, deviceID)
}

func (s *Server) postDeviceLog(w http.ResponseWriter, r *http.Request) {
	dev, ok := s.authenticateDevice(w, r)
	if !ok {
		return
	}
	if dev.AccountID == "" {
		writeErr(w, http.StatusForbidden, "Gerät ist nicht gekoppelt")
		return
	}
	if !dev.LogUpload {
		writeErr(w, http.StatusForbidden, "Log-Upload ist aus")
		return
	}
	var body struct {
		Reason string `json:"reason"`
		Text   string `json:"text"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(domain.MaxDeviceLogBytes)+4096)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Ungültige Eingabe")
		return
	}
	reason, text, msg := cleanDeviceLog(body.Reason, body.Text)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.store.SaveDeviceLog(r.Context(), dev.ID, reason, text, s.now()); err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putDeviceName(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name, msg := cleanDeviceName(body.Name)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.store.SetDeviceName(r.Context(), acc.ID, deviceID, name); err != nil {
		if !writeDeviceErr(w, err) {
			internal(w, err)
		}
		return
	}
	s.writeDevice(w, r, acc, deviceID)
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteDevice(r.Context(), acc.ID, deviceID); err != nil {
		if !writeDeviceErr(w, err) {
			internal(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adoptDevice(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	var body struct {
		FromID string `json:"from_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	fromID, ok := canonicalUUID(body.FromID)
	if !ok || fromID == deviceID {
		writeErr(w, http.StatusBadRequest, "Ungültige Eingabe")
		return
	}
	if _, err := s.store.AdoptDevice(r.Context(), acc.ID, deviceID, fromID); err != nil {
		if !writeDeviceErr(w, err) {
			internal(w, err)
		}
		return
	}
	s.writeDevice(w, r, acc, deviceID)
}

func writeDeviceErr(w http.ResponseWriter, err error) bool {
	status, msg, ok := deviceFailure(err)
	if !ok {
		return false
	}
	writeErr(w, status, msg)
	return true
}

const (
	marginOff     = "off"
	marginText    = "text"
	marginQR      = "qr"
	maxMarginText = 80
	maxMarginURL  = 300
)

// cleanMargin prüft Hintergrund, Text und QR. Aus braucht weder Text noch Adresse.
func cleanMargin(mode, text, rawURL, color string) (string, string, string, string, string) {
	mode = strings.TrimSpace(mode)
	text = strings.Join(strings.Fields(text), " ")
	rawURL = strings.TrimSpace(rawURL)
	color, colorMsg := cleanMarginColor(color)
	if colorMsg != "" {
		return "", "", "", "", colorMsg
	}
	switch mode {
	case "", marginOff:
		return marginOff, text, rawURL, color, ""
	case marginText, marginQR:
	default:
		return "", "", "", "", "Rand ist ungültig"
	}
	if text == "" {
		return "", "", "", "", "Text für den Rand fehlt"
	}
	if utf8.RuneCountInString(text) > maxMarginText {
		return "", "", "", "", "Text für den Rand ist zu lang"
	}
	if mode == marginText {
		return marginText, text, rawURL, color, ""
	}
	if rawURL == "" {
		return "", "", "", "", "Adresse für den QR-Code fehlt"
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "https://" + rawURL
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", "", "", "", "Adresse für den QR-Code ist ungültig"
	}
	if utf8.RuneCountInString(rawURL) > maxMarginURL {
		return "", "", "", "", "Adresse für den QR-Code ist zu lang"
	}
	return marginQR, text, rawURL, color, ""
}

func marginColor(raw string) string {
	color, msg := cleanMarginColor(raw)
	if msg != "" {
		return "#000000"
	}
	return color
}

func cleanMarginColor(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "#000000", ""
	}
	if len(raw) == 7 && raw[0] == '#' {
		for i := 1; i < 7; i++ {
			c := raw[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return "", "Hintergrundfarbe ist ungültig"
			}
		}
		return strings.ToLower(raw), ""
	}
	return "", "Hintergrundfarbe ist ungültig"
}

func cleanDeviceLog(reason, text string) (string, string, string) {
	reason = strings.Join(strings.Fields(reason), " ")
	text = strings.ReplaceAll(text, "\x00", "")
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", "Log fehlt"
	}
	if len(text) > domain.MaxDeviceLogBytes {
		return "", "", "Log ist zu groß"
	}
	if !utf8.ValidString(text) || !utf8.ValidString(reason) {
		return "", "", "Log ist ungültig"
	}
	if utf8.RuneCountInString(reason) > domain.MaxDeviceLogReason {
		reason = string([]rune(reason)[:domain.MaxDeviceLogReason])
	}
	return reason, text, ""
}

// cleanDeviceName kürzt Leerzeichen. Ein leerer Name ist erlaubt und löscht die Bezeichnung.
func cleanDeviceName(raw string) (string, string) {
	name := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(name) > 120 {
		return "", "Name ist zu lang"
	}
	return name, ""
}

func (s *Server) authenticateDevice(w http.ResponseWriter, r *http.Request) (store.Device, bool) {
	id, ok := canonicalUUID(r.Header.Get("X-Device-Id"))
	if !ok {
		writeErr(w, http.StatusUnauthorized, "Anmeldung fehlgeschlagen")
		return store.Device{}, false
	}
	secret, _, err := totp.CanonicalSecret(r.Header.Get("X-Device-Secret"))
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "Anmeldung fehlgeschlagen")
		return store.Device{}, false
	}
	dev, err := s.store.AuthenticateDevice(r.Context(), id, secret, s.now())
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrSecretMismatch) {
		writeErr(w, http.StatusUnauthorized, "Anmeldung fehlgeschlagen")
		return store.Device{}, false
	}
	if err != nil {
		internal(w, err)
		return store.Device{}, false
	}
	return dev, true
}

func (s *Server) deviceState(dev store.Device) map[string]any {
	orient, edge, rot, err := display.Normalize(dev.Orientation, dev.BottomEdge)
	if err != nil {
		orient, edge, rot = display.Landscape, "", 0
	}
	state := map[string]any{
		"paired":           dev.AccountID != "",
		"server_time":      jsonTime(s.now()),
		"orientation":      orient,
		"rotation_degrees": rot,
	}
	if edge != "" {
		state["bottom_edge"] = edge
	}
	putScreen(state, dev)
	if dev.Place.Set {
		state["location"] = placeJSON(dev.Place)
	}
	if dev.AccountID == "" {
		if raw, err := totp.Decode(dev.Secret); err == nil {
			state["pairing_code"] = totp.Code(raw, s.now())
		}
		return state
	}
	state["group_id"] = dev.GroupID
	state["log_upload"] = dev.LogUpload
	putMargin(state, dev)
	return state
}

func putMargin(state map[string]any, dev store.Device) {
	mode := dev.MarginMode
	color := dev.MarginColor
	if color == "" {
		color = "#000000"
	}
	text := strings.TrimSpace(dev.MarginText)
	if mode != "text" && mode != "qr" {
		mode = "off"
	}
	if mode != "off" && text == "" {
		mode = "off"
	}
	if mode == "off" && color == "#000000" {
		return
	}
	item := map[string]any{
		"mode":  mode,
		"text":  dev.MarginText,
		"color": color,
	}
	if mode == "qr" && dev.MarginURL != "" {
		item["url"] = dev.MarginURL
	}
	state["margin"] = item
}

func deviceJSON(dev store.Device, suggestion place.Place) map[string]any {
	item := sDeviceState(dev)
	item["id"] = dev.ID
	item["name"] = dev.Name
	item["group_id"] = dev.GroupID
	item["last_seen_at"] = jsonTime(dev.LastSeen)
	item["location"] = nil
	item["suggested_location"] = nil
	if dev.Place.Set {
		item["location"] = placeJSON(dev.Place)
	}
	if suggestion.Set {
		item["suggested_location"] = placeJSON(suggestion)
	}
	if dev.HasPair {
		item["paired_at"] = jsonTime(dev.PairedAt)
	}
	if dev.SoftwareVersion != "" {
		item["software_version"] = dev.SoftwareVersion
	}
	if dev.Board != "" {
		item["board"] = dev.Board
	}
	if dev.SoftwareBuilt != "" {
		item["software_built"] = dev.SoftwareBuilt
	}
	if dev.DiskFree != nil {
		item["disk_free_bytes"] = *dev.DiskFree
	}
	if dev.DiskTotal != nil {
		item["disk_total_bytes"] = *dev.DiskTotal
	}
	if dev.ImageCount != nil {
		item["image_count"] = *dev.ImageCount
	}
	if dev.VideoCount != nil {
		item["video_count"] = *dev.VideoCount
	}
	item["margin_mode"] = dev.MarginMode
	item["margin_text"] = dev.MarginText
	item["margin_url"] = dev.MarginURL
	item["margin_color"] = dev.MarginColor
	item["log_upload"] = dev.LogUpload
	return item
}

func sDeviceState(dev store.Device) map[string]any {
	orient, edge, rot, err := display.Normalize(dev.Orientation, dev.BottomEdge)
	if err != nil {
		orient, edge, rot = display.Landscape, "", 0
	}
	item := map[string]any{
		"orientation":      orient,
		"rotation_degrees": rot,
	}
	if edge != "" {
		item["bottom_edge"] = edge
	}
	putScreen(item, dev)
	return item
}

func putScreen(item map[string]any, dev store.Device) {
	if dev.ScreenWidth > 0 && dev.ScreenHeight > 0 {
		item["screen_width"] = dev.ScreenWidth
		item["screen_height"] = dev.ScreenHeight
	}
}

// noteCard speichert Platz und Medienzahl der Datenpartition. Fehlende Kopffelder bleiben stehen.
func (s *Server) noteCard(r *http.Request, dev store.Device) (store.Device, error) {
	free, freeOK := headerCount(r, "X-Screeno-Free")
	total, totalOK := headerCount(r, "X-Screeno-Total")
	images, imagesOK := headerCount(r, "X-Screeno-Images")
	videos, videosOK := headerCount(r, "X-Screeno-Videos")
	if !freeOK && !totalOK && !imagesOK && !videosOK {
		return dev, nil
	}
	var freeP, totalP, imagesP, videosP *int64
	if freeOK {
		freeP = &free
		dev.DiskFree = freeP
	}
	if totalOK {
		totalP = &total
		dev.DiskTotal = totalP
	}
	if imagesOK {
		imagesP = &images
		dev.ImageCount = imagesP
	}
	if videosOK {
		videosP = &videos
		dev.VideoCount = videosP
	}
	if err := s.store.SetCard(r.Context(), dev.ID, freeP, totalP, imagesP, videosP); err != nil {
		return dev, err
	}
	return dev, nil
}

func headerCount(r *http.Request, name string) (int64, bool) {
	raw := strings.TrimSpace(r.Header.Get(name))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 || n > 1<<52 {
		return 0, false
	}
	return n, true
}

// noteScreen speichert eine mitgeschickte Bildgröße. Fehlt sie, bleibt der letzte Wert.
func (s *Server) noteScreen(r *http.Request, dev store.Device, width, height int) (store.Device, error) {
	w, h, ok := display.ScreenPixels(width, height)
	if !ok {
		parsedW, errW := strconv.Atoi(strings.TrimSpace(r.Header.Get("X-Screen-Width")))
		parsedH, errH := strconv.Atoi(strings.TrimSpace(r.Header.Get("X-Screen-Height")))
		if errW != nil || errH != nil {
			return dev, nil
		}
		w, h, ok = display.ScreenPixels(parsedW, parsedH)
		if !ok {
			return dev, nil
		}
	}
	if dev.ScreenWidth == w && dev.ScreenHeight == h {
		return dev, nil
	}
	if err := s.store.SetScreenSize(r.Context(), dev.ID, w, h); err != nil {
		return dev, err
	}
	dev.ScreenWidth = w
	dev.ScreenHeight = h
	return dev, nil
}

func suggestionFor(account place.Place, groups []store.Group, groupID string) place.Place {
	for _, g := range groups {
		if g.ID == groupID && g.Place.Set {
			return g.Place
		}
	}
	if account.Set {
		return account
	}
	return place.Place{}
}

func canonicalUUID(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	parts := strings.Split(s, "-")
	if len(parts) != 5 {
		return "", false
	}
	lens := []int{8, 4, 4, 4, 12}
	for i, p := range parts {
		if len(p) != lens[i] {
			return "", false
		}
		for _, r := range p {
			switch {
			case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
			default:
				return "", false
			}
		}
	}
	return strings.Join(parts, "-"), true
}
