package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"screeno/server/internal/display"
	"screeno/server/internal/domain"
	"screeno/server/internal/place"
	"screeno/server/internal/store"
)

type itemJSON struct {
	Position        int     `json:"position"`
	MediaID         string  `json:"media_id"`
	DurationSeconds int     `json:"duration_seconds"`
	DurationMs      int     `json:"duration_ms,omitempty"`
	LandscapeURL    string  `json:"landscape_url"`
	PortraitURL     *string `json:"portrait_url"`
	URL             string  `json:"url,omitempty"`
	Fit             string  `json:"fit,omitempty"`
	SourceWidth     int     `json:"source_width,omitempty"`
	SourceHeight    int     `json:"source_height,omitempty"`
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groups, err := s.store.Groups(r.Context(), acc.ID)
	if err != nil {
		internal(w, err)
		return
	}
	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		out = append(out, groupJSON(g))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		writeErr(w, http.StatusBadRequest, "Name fehlt oder ist zu lang")
		return
	}
	g, err := s.store.CreateGroup(r.Context(), acc.ID, name, s.now())
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, groupJSON(g))
}

func groupJSON(g store.Group) map[string]any {
	item := map[string]any{
		"id":       g.ID,
		"name":     g.Name,
		"location": nil,
	}
	if g.Place.Set {
		item["location"] = placeJSON(g.Place)
	}
	return item
}

func placeJSON(p place.Place) map[string]any {
	return map[string]any{
		"address":   p.Address,
		"latitude":  p.Latitude,
		"longitude": p.Longitude,
		"timezone":  p.Timezone,
	}
}

func (s *Server) getLoop(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	if !validID(groupID) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	if _, err := s.ownedGroup(r, acc.ID, groupID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
			return
		}
		internal(w, err)
		return
	}
	items, err := s.loopItems(r, groupID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"group_id": groupID, "items": items})
}

func (s *Server) putLoop(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	if !validID(groupID) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	var body struct {
		Items []loopDraftReq `json:"items"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	drafts, ok := parseLoopDrafts(w, body.Items)
	if !ok {
		return
	}
	err := s.store.ReplaceLoop(r.Context(), acc.ID, groupID, drafts)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	if errors.Is(err, store.ErrMediaOwner) {
		writeErr(w, http.StatusBadRequest, "Medium gehört nicht zu diesem Account")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	items, err := s.loopItems(r, groupID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"group_id": groupID, "items": items})
}

func (s *Server) ownedGroup(r *http.Request, accountID, groupID string) (store.Group, error) {
	groups, err := s.store.Groups(r.Context(), accountID)
	if err != nil {
		return store.Group{}, err
	}
	for _, g := range groups {
		if g.ID == groupID {
			return g, nil
		}
	}
	return store.Group{}, store.ErrNotFound
}

type loopDraftReq struct {
	MediaID         string `json:"media_id"`
	DurationSeconds int    `json:"duration_seconds"`
}

func parseLoopDrafts(w http.ResponseWriter, items []loopDraftReq) ([]store.LoopDraft, bool) {
	if len(items) > domain.MaxLoopItems {
		writeErr(w, http.StatusBadRequest, "Schleife ist zu lang")
		return nil, false
	}
	drafts := make([]store.LoopDraft, 0, len(items))
	for _, item := range items {
		if !validID(item.MediaID) {
			writeErr(w, http.StatusBadRequest, "Medium nicht gefunden")
			return nil, false
		}
		seconds := item.DurationSeconds
		if seconds == 0 {
			seconds = domain.DefaultSpotSeconds
		}
		if seconds < 1 || seconds > domain.MaxSpotSeconds {
			writeErr(w, http.StatusBadRequest, "Spot ist länger als 30 Sekunden oder kürzer als eine Sekunde")
			return nil, false
		}
		drafts = append(drafts, store.LoopDraft{MediaID: item.MediaID, DurationSeconds: seconds})
	}
	return drafts, true
}

func (s *Server) loopItems(r *http.Request, groupID string) ([]itemJSON, error) {
	rows, err := s.store.Loop(r.Context(), groupID)
	if err != nil {
		return nil, err
	}
	return rowsToItems(rows), nil
}

func rowsToItems(rows []store.LoopRow) []itemJSON {
	items := make([]itemJSON, 0, len(rows))
	for _, row := range rows {
		item := itemJSON{
			Position:        row.Position,
			MediaID:         row.MediaID,
			DurationSeconds: row.DurationSeconds,
			DurationMs:      row.DurationMs,
			LandscapeURL:    "/v1/media/" + row.MediaID + "/landscape",
			SourceWidth:     row.SourceWidth,
			SourceHeight:    row.SourceHeight,
		}
		if row.HasPortrait {
			u := "/v1/media/" + row.MediaID + "/portrait"
			item.PortraitURL = &u
		}
		items = append(items, item)
	}
	return items
}

func rowsToPlayback(rows []store.LoopRow, orientation string) []itemJSON {
	items := rowsToItems(rows)
	for i := range rows {
		variant, fit := display.Rendition(orientation, rows[i].HasPortrait)
		items[i].URL = "/v1/media/" + rows[i].MediaID + "/" + variant
		items[i].Fit = fit
	}
	return items
}
