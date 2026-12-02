package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"screeno/server/internal/domain"
	"screeno/server/internal/schedule"
	"screeno/server/internal/store"
)

func (s *Server) listWindows(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	if !validID(groupID) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	windows, err := s.store.Windows(r.Context(), acc.ID, groupID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	loops, err := s.store.WindowLoops(r.Context(), acc.ID, groupID)
	if err != nil {
		internal(w, err)
		return
	}
	out := make([]map[string]any, 0, len(windows))
	for _, window := range windows {
		out = append(out, windowJSON(window, rowsToItems(loops[window.ID])))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"group_id": groupID,
		"timezone": domain.DefaultTimezone,
		"windows":  out,
	})
}

func (s *Server) createWindow(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	if !validID(groupID) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return
	}
	fields, ok := s.readWindow(w, r)
	if !ok {
		return
	}
	created, err := s.store.CreateWindow(r.Context(), acc.ID, store.Window{
		GroupID:     groupID,
		Name:        fields.name,
		Weekdays:    int(fields.weekdays),
		StartMinute: fields.start,
		EndMinute:   fields.end,
	}, fields.items)
	if writeWindowStoreErr(w, err) {
		return
	}
	s.writeWindow(w, r, http.StatusCreated, created)
}

func (s *Server) updateWindow(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	windowID := r.PathValue("windowID")
	if !validID(groupID) || !validID(windowID) {
		writeErr(w, http.StatusNotFound, "Zeitfenster nicht gefunden")
		return
	}
	fields, ok := s.readWindow(w, r)
	if !ok {
		return
	}
	updated, err := s.store.UpdateWindow(r.Context(), acc.ID, store.Window{
		ID:          windowID,
		GroupID:     groupID,
		Name:        fields.name,
		Weekdays:    int(fields.weekdays),
		StartMinute: fields.start,
		EndMinute:   fields.end,
	}, fields.items)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Zeitfenster nicht gefunden")
		return
	}
	if writeWindowStoreErr(w, err) {
		return
	}
	s.writeWindow(w, r, http.StatusOK, updated)
}

func (s *Server) deleteWindow(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("id")
	windowID := r.PathValue("windowID")
	if !validID(groupID) || !validID(windowID) {
		writeErr(w, http.StatusNotFound, "Zeitfenster nicht gefunden")
		return
	}
	err := s.store.DeleteWindow(r.Context(), acc.ID, groupID, windowID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Zeitfenster nicht gefunden")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type windowFields struct {
	name     string
	weekdays uint8
	start    int
	end      int
	items    []store.LoopDraft
}

func (s *Server) readWindow(w http.ResponseWriter, r *http.Request) (windowFields, bool) {
	var body struct {
		Name     string         `json:"name"`
		Weekdays []string       `json:"weekdays"`
		Start    string         `json:"start"`
		End      string         `json:"end"`
		Items    []loopDraftReq `json:"items"`
	}
	if !decodeJSON(w, r, &body) {
		return windowFields{}, false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		writeErr(w, http.StatusBadRequest, "Name fehlt oder ist zu lang")
		return windowFields{}, false
	}
	days, err := schedule.ParseWeekdays(body.Weekdays)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Wochentag fehlt oder ist ungültig")
		return windowFields{}, false
	}
	start, err := schedule.ParseClock(body.Start)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Uhrzeit ist ungültig")
		return windowFields{}, false
	}
	end, err := schedule.ParseClock(body.End)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Uhrzeit ist ungültig")
		return windowFields{}, false
	}
	start, end, err = schedule.Normalize(start, end)
	if errors.Is(err, schedule.ErrEmpty) {
		writeErr(w, http.StatusBadRequest, "Zeitfenster ist leer")
		return windowFields{}, false
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Uhrzeit ist ungültig")
		return windowFields{}, false
	}
	items, ok := parseLoopDrafts(w, body.Items)
	if !ok {
		return windowFields{}, false
	}
	return windowFields{name: name, weekdays: days, start: start, end: end, items: items}, true
}

func (s *Server) writeWindow(w http.ResponseWriter, r *http.Request, status int, window store.Window) {
	rows, err := s.store.LoopForWindow(r.Context(), window.ID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, status, windowJSON(window, rowsToItems(rows)))
}

func windowJSON(window store.Window, items []itemJSON) map[string]any {
	return map[string]any{
		"id":       window.ID,
		"name":     window.Name,
		"weekdays": schedule.FormatWeekdays(uint8(window.Weekdays & 0x7f)),
		"start":    schedule.FormatClock(window.StartMinute),
		"end":      schedule.FormatClock(window.EndMinute),
		"items":    items,
	}
}

func writeWindowStoreErr(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return true
	case errors.Is(err, store.ErrMediaOwner):
		writeErr(w, http.StatusBadRequest, "Medium gehört nicht zu diesem Account")
		return true
	case errors.Is(err, store.ErrOverlap):
		writeErr(w, http.StatusConflict, "Zeitfenster überschneidet sich mit einem anderen")
		return true
	case errors.Is(err, store.ErrTooMany):
		writeErr(w, http.StatusBadRequest, "Zu viele Zeitfenster")
		return true
	default:
		internal(w, err)
		return true
	}
}
