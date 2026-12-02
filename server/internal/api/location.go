package api

import (
	"errors"
	"net/http"

	"screeno/server/internal/display"
	"screeno/server/internal/place"
	"screeno/server/internal/store"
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
