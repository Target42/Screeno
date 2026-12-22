package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"screeno/server/internal/display"
	"screeno/server/internal/domain"
	"screeno/server/internal/place"
	"screeno/server/internal/store"
)

var (
	nominatimMu   sync.Mutex
	nominatimLast time.Time
	nominatimURL  = "https://nominatim.openstreetmap.org/reverse"
)

func (s *Server) putAccountPlace(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	p, ok := readPlace(w, r)
	if !ok {
		return
	}
	if err := s.store.SetAccountPlace(r.Context(), acc.ID, p); err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, placeJSON(p))
}

func (s *Server) deleteAccountPlace(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	if err := s.store.ClearAccountPlace(r.Context(), acc.ID); err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putGroupPlace(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	if !validID(groupID) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	p, ok := readPlace(w, r)
	if !ok {
		return
	}
	if err := s.store.SetGroupPlace(r.Context(), acc.ID, groupID, p); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
			return
		}
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, placeJSON(p))
}

func (s *Server) deleteGroupPlace(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	if !validID(groupID) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	if err := s.store.ClearGroupPlace(r.Context(), acc.ID, groupID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
			return
		}
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putOrientation(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	var body struct {
		Orientation string `json:"orientation"`
		BottomEdge  string `json:"bottom_edge"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	orient, edge, _, err := display.Normalize(body.Orientation, body.BottomEdge)
	if errors.Is(err, display.ErrOrientation) {
		writeErr(w, http.StatusBadRequest, "Ausrichtung ist ungültig")
		return
	}
	if errors.Is(err, display.ErrEdge) {
		if body.Orientation == display.Landscape {
			writeErr(w, http.StatusBadRequest, "Quer hat keine Kante unten")
			return
		}
		writeErr(w, http.StatusBadRequest, "Bei Hochkant fehlt, welche Kante unten ist")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	if err := s.store.SetDeviceOrientation(r.Context(), acc.ID, deviceID, orient, edge); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Gerät nicht gefunden")
			return
		}
		internal(w, err)
		return
	}
	s.writeDevice(w, r, acc, deviceID)
}

func (s *Server) putDevicePlace(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	p, ok := readPlace(w, r)
	if !ok {
		return
	}
	if err := s.store.SetDevicePlace(r.Context(), acc.ID, deviceID, p); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Gerät nicht gefunden")
			return
		}
		internal(w, err)
		return
	}
	s.writeDevice(w, r, acc, deviceID)
}

func (s *Server) deleteDevicePlace(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	deviceID, ok := devicePath(w, r)
	if !ok {
		return
	}
	if err := s.store.ClearDevicePlace(r.Context(), acc.ID, deviceID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Gerät nicht gefunden")
			return
		}
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writeDevice(w http.ResponseWriter, r *http.Request, acc store.Account, deviceID string) {
	dev, err := s.store.DeviceOf(r.Context(), acc.ID, deviceID)
	if err != nil {
		internal(w, err)
		return
	}
	groups, err := s.store.Groups(r.Context(), acc.ID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, deviceJSON(dev, suggestionFor(acc.Place, groups, dev.GroupID)))
}

func devicePath(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := canonicalUUID(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "Gerät nicht gefunden")
		return "", false
	}
	return id, true
}

func readPlace(w http.ResponseWriter, r *http.Request) (place.Place, bool) {
	var body struct {
		Address   string   `json:"address"`
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
		Timezone  string   `json:"timezone"`
	}
	if !decodeJSON(w, r, &body) {
		return place.Place{}, false
	}
	if body.Latitude == nil || body.Longitude == nil {
		writeErr(w, http.StatusBadRequest, "Standort fehlt")
		return place.Place{}, false
	}
	p, err := place.Parse(body.Address, *body.Latitude, *body.Longitude, body.Timezone)
	if errors.Is(err, place.ErrAddress) {
		writeErr(w, http.StatusBadRequest, "Adresse fehlt oder ist zu lang")
		return place.Place{}, false
	}
	if errors.Is(err, place.ErrPoint) {
		writeErr(w, http.StatusBadRequest, "Standort liegt außerhalb der Karte")
		return place.Place{}, false
	}
	if errors.Is(err, place.ErrTimezone) {
		writeErr(w, http.StatusBadRequest, "Zeitzone ist unbekannt")
		return place.Place{}, false
	}
	if err != nil {
		internal(w, err)
		return place.Place{}, false
	}
	return p, true
}

func parsePlaceForm(address, latRaw, lonRaw, timezone string) (place.Place, string) {
	lat, errLat := strconv.ParseFloat(strings.TrimSpace(latRaw), 64)
	lon, errLon := strconv.ParseFloat(strings.TrimSpace(lonRaw), 64)
	if errLat != nil || errLon != nil {
		return place.Place{}, "Standort fehlt"
	}
	p, err := place.Parse(address, lat, lon, timezone)
	if errors.Is(err, place.ErrAddress) {
		return place.Place{}, "Adresse fehlt oder ist zu lang"
	}
	if errors.Is(err, place.ErrPoint) {
		return place.Place{}, "Standort liegt außerhalb der Karte"
	}
	if errors.Is(err, place.ErrTimezone) {
		return place.Place{}, "Zeitzone ist unbekannt"
	}
	if err != nil {
		return place.Place{}, "Standort ist ungültig"
	}
	return p, ""
}

type accountPlaceFields struct {
	Set       bool
	Address   string
	Latitude  string
	Longitude string
	Timezone  string
	MapLat    string
	MapLon    string
	MapZoom   string
}

func accountPlaceView(p place.Place) accountPlaceFields {
	view := accountPlaceFields{
		Timezone: domain.DefaultTimezone,
		MapLat:   "51.16",
		MapLon:   "10.45",
		MapZoom:  "6",
	}
	if !p.Set {
		return view
	}
	view.Set = true
	view.Address = p.Address
	view.Latitude = formatCoord(p.Latitude)
	view.Longitude = formatCoord(p.Longitude)
	view.Timezone = p.Timezone
	view.MapLat = view.Latitude
	view.MapLon = view.Longitude
	view.MapZoom = "15"
	return view
}

func fillPlace(row *deviceRow, dev store.Device, suggestion place.Place) {
	row.Timezone = domain.DefaultTimezone
	row.MapLat = "51.16"
	row.MapLon = "10.45"
	row.MapZoom = "6"
	shown := suggestion
	if dev.Place.Set {
		shown = dev.Place
		row.PlaceSet = true
	}
	if !shown.Set {
		return
	}
	row.Address = shown.Address
	row.Latitude = formatCoord(shown.Latitude)
	row.Longitude = formatCoord(shown.Longitude)
	row.Timezone = shown.Timezone
	row.MapLat = row.Latitude
	row.MapLon = row.Longitude
	row.MapZoom = "15"
}

func formatCoord(v float64) string {
	return strconv.FormatFloat(v, 'f', 6, 64)
}

func (s *Server) reversePlace(w http.ResponseWriter, r *http.Request) {
	if _, err := s.currentAccount(r); err != nil {
		writeErr(w, http.StatusUnauthorized, "Anmeldung fehlt")
		return
	}
	lat, errLat := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("breite")), 64)
	lon, errLon := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("laenge")), 64)
	if errLat != nil || errLon != nil {
		writeErr(w, http.StatusBadRequest, "Standort fehlt")
		return
	}
	if _, err := place.Parse("Ort", lat, lon, ""); err != nil {
		writeErr(w, http.StatusBadRequest, "Standort liegt außerhalb der Karte")
		return
	}
	address, err := lookupAddress(r, lat, lon)
	if err != nil || address == "" {
		writeJSON(w, http.StatusOK, map[string]string{"address": ""})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"address": address})
}

func lookupAddress(r *http.Request, lat, lon float64) (string, error) {
	nominatimMu.Lock()
	wait := time.Second - time.Since(nominatimLast)
	if wait > 0 {
		nominatimMu.Unlock()
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
			return "", r.Context().Err()
		case <-timer.C:
		}
		nominatimMu.Lock()
	}
	nominatimLast = time.Now()
	nominatimMu.Unlock()

	q := url.Values{}
	q.Set("lat", strconv.FormatFloat(lat, 'f', 6, 64))
	q.Set("lon", strconv.FormatFloat(lon, 'f', 6, 64))
	q.Set("format", "jsonv2")
	q.Set("accept-language", "de")
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, nominatimURL+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Screeno/1.17")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("nominatim")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return "", err
	}
	var parsed struct {
		DisplayName string `json:"display_name"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	address := strings.TrimSpace(parsed.DisplayName)
	if utf8.RuneCountInString(address) > 200 {
		runes := []rune(address)
		address = string(runes[:200])
	}
	return address, nil
}
