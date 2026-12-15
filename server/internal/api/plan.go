package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"screeno/server/internal/domain"
	"screeno/server/internal/schedule"
	"screeno/server/internal/store"
)

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	sch, err := s.store.Schedule(r.Context(), acc.ID, groupID)
	if err != nil {
		writePlanStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, editorSchedule(groupID, sch))
}

func (s *Server) putDay(w http.ResponseWriter, r *http.Request) {
	s.putPlanDay(w, r, "")
}

func (s *Server) putPeriodDay(w http.ResponseWriter, r *http.Request) {
	s.putPlanDay(w, r, r.PathValue("periodID"))
}

func (s *Server) putPlanDay(w http.ResponseWriter, r *http.Request, periodID string) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	weekday, ok := pathWeekday(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode  string          `json:"mode"`
		Items *[]loopDraftReq `json:"items"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	sch, planID, ok := s.planID(w, r, acc.ID, groupID, periodID)
	if !ok {
		return
	}
	mode := strings.TrimSpace(body.Mode)
	if mode != "" {
		var err error
		mode, err = schedule.ParseMode(mode)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "Angabe zum Tag ist ungültig")
			return
		}
	}
	if err := s.store.SetDayMode(r.Context(), acc.ID, planID, weekday, mode); err != nil {
		writePlanStoreErr(w, err)
		return
	}
	if mode == schedule.ModeOwn && body.Items != nil {
		items, ok := parseLoopDrafts(w, *body.Items)
		if !ok {
			return
		}
		if err := s.store.ReplaceDayLoop(r.Context(), acc.ID, planID, weekday, items); err != nil {
			writePlanStoreErr(w, err)
			return
		}
	}
	sch, err := s.store.Schedule(r.Context(), acc.ID, groupID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dayEditor(planID, weekday, sch))
}

func (s *Server) createDayWindow(w http.ResponseWriter, r *http.Request) {
	s.createPlanWindow(w, r, "")
}

func (s *Server) createPeriodWindow(w http.ResponseWriter, r *http.Request) {
	s.createPlanWindow(w, r, r.PathValue("periodID"))
}

func (s *Server) createPlanWindow(w http.ResponseWriter, r *http.Request, periodID string) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	weekday, ok := pathWeekday(w, r)
	if !ok {
		return
	}
	fields, ok := s.readWindow(w, r)
	if !ok {
		return
	}
	_, planID, ok := s.planID(w, r, acc.ID, groupID, periodID)
	if !ok {
		return
	}
	created, err := s.store.CreatePlanWindow(r.Context(), acc.ID, store.PlanWindow{
		PlanID:      planID,
		Name:        fields.name,
		Weekday:     weekday,
		StartMinute: fields.start,
		EndMinute:   fields.end,
	}, fields.items)
	if writePlanStoreErr(w, err) {
		return
	}
	s.writeWindow(w, r, http.StatusCreated, created)
}

func (s *Server) updateWindow(w http.ResponseWriter, r *http.Request) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	windowID := r.PathValue("windowID")
	if !validID(windowID) {
		writeErr(w, http.StatusNotFound, "Zeitfenster nicht gefunden")
		return
	}
	fields, ok := s.readWindow(w, r)
	if !ok {
		return
	}
	updated, err := s.store.UpdatePlanWindow(r.Context(), acc.ID, groupID, store.PlanWindow{
		ID:          windowID,
		Name:        fields.name,
		StartMinute: fields.start,
		EndMinute:   fields.end,
	}, fields.items)
	if writePlanStoreErr(w, err) {
		return
	}
	s.writeWindow(w, r, http.StatusOK, updated)
}

func (s *Server) deleteWindow(w http.ResponseWriter, r *http.Request) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	windowID := r.PathValue("windowID")
	if !validID(windowID) {
		writeErr(w, http.StatusNotFound, "Zeitfenster nicht gefunden")
		return
	}
	err := s.store.DeletePlanWindow(r.Context(), acc.ID, groupID, windowID)
	if writePlanStoreErr(w, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) createPeriod(w http.ResponseWriter, r *http.Request) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	fields, ok := s.readPeriod(w, r, true)
	if !ok {
		return
	}
	created, err := s.store.CreatePeriod(r.Context(), acc.ID, store.Plan{
		GroupID:   groupID,
		Name:      fields.name,
		StartDate: fields.start,
		EndDate:   fields.end,
	}, fields.items)
	if writePlanStoreErr(w, err) {
		return
	}
	sch, err := s.store.Schedule(r.Context(), acc.ID, groupID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, periodEditor(created, sch))
}

func (s *Server) updatePeriod(w http.ResponseWriter, r *http.Request) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	periodID := r.PathValue("periodID")
	if !validID(periodID) {
		writeErr(w, http.StatusNotFound, "Zeitraum nicht gefunden")
		return
	}
	fields, ok := s.readPeriod(w, r, true)
	if !ok {
		return
	}
	updated, err := s.store.UpdatePeriod(r.Context(), acc.ID, store.Plan{
		ID:        periodID,
		GroupID:   groupID,
		Name:      fields.name,
		StartDate: fields.start,
		EndDate:   fields.end,
	}, fields.items, true)
	if writePlanStoreErr(w, err) {
		return
	}
	sch, err := s.store.Schedule(r.Context(), acc.ID, groupID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, periodEditor(updated, sch))
}

func (s *Server) deletePeriod(w http.ResponseWriter, r *http.Request) {
	acc, groupID, ok := s.ownedGroupID(w, r)
	if !ok {
		return
	}
	periodID := r.PathValue("periodID")
	if !validID(periodID) {
		writeErr(w, http.StatusNotFound, "Zeitraum nicht gefunden")
		return
	}
	err := s.store.DeletePeriod(r.Context(), acc.ID, groupID, periodID)
	if writePlanStoreErr(w, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type windowFields struct {
	name  string
	start int
	end   int
	items []store.LoopDraft
}

type periodFields struct {
	name  string
	start string
	end   string
	items []store.LoopDraft
}

func (s *Server) readWindow(w http.ResponseWriter, r *http.Request) (windowFields, bool) {
	var body struct {
		Name  string         `json:"name"`
		Start string         `json:"start"`
		End   string         `json:"end"`
		Items []loopDraftReq `json:"items"`
	}
	if !decodeJSON(w, r, &body) {
		return windowFields{}, false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		writeErr(w, http.StatusBadRequest, "Name fehlt oder ist zu lang")
		return windowFields{}, false
	}
	start, end, ok := readClock(w, body.Start, body.End)
	if !ok {
		return windowFields{}, false
	}
	items, ok := parseLoopDrafts(w, body.Items)
	if !ok {
		return windowFields{}, false
	}
	return windowFields{name: name, start: start, end: end, items: items}, true
}

func (s *Server) readPeriod(w http.ResponseWriter, r *http.Request, withItems bool) (periodFields, bool) {
	var body struct {
		Name  string         `json:"name"`
		Start string         `json:"start"`
		End   string         `json:"end"`
		Items []loopDraftReq `json:"items"`
	}
	if !decodeJSON(w, r, &body) {
		return periodFields{}, false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		writeErr(w, http.StatusBadRequest, "Name fehlt oder ist zu lang")
		return periodFields{}, false
	}
	if _, _, err := schedule.DateRange(body.Start, body.End); err != nil {
		writeErr(w, http.StatusBadRequest, "Datum ist ungültig")
		return periodFields{}, false
	}
	var items []store.LoopDraft
	if withItems {
		var ok bool
		items, ok = parseLoopDrafts(w, body.Items)
		if !ok {
			return periodFields{}, false
		}
	}
	return periodFields{
		name:  name,
		start: strings.TrimSpace(body.Start),
		end:   strings.TrimSpace(body.End),
		items: items,
	}, true
}

func readClock(w http.ResponseWriter, startRaw, endRaw string) (int, int, bool) {
	start, err := schedule.ParseClock(startRaw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Uhrzeit ist ungültig")
		return 0, 0, false
	}
	end, err := schedule.ParseClock(endRaw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Uhrzeit ist ungültig")
		return 0, 0, false
	}
	start, end, err = schedule.Normalize(start, end)
	if errors.Is(err, schedule.ErrEmpty) {
		writeErr(w, http.StatusBadRequest, "Zeitfenster ist leer")
		return 0, 0, false
	}
	if errors.Is(err, schedule.ErrSameDay) {
		writeErr(w, http.StatusBadRequest, "Zeitfenster endet am selben Tag")
		return 0, 0, false
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Uhrzeit ist ungültig")
		return 0, 0, false
	}
	return start, end, true
}

func pathWeekday(w http.ResponseWriter, r *http.Request) (int, bool) {
	day, err := schedule.ParseWeekday(r.PathValue("weekday"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Wochentag fehlt oder ist ungültig")
		return 0, false
	}
	return day, true
}

func (s *Server) ownedGroupID(w http.ResponseWriter, r *http.Request) (store.Account, string, bool) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return store.Account{}, "", false
	}
	groupID := r.PathValue("id")
	if !validID(groupID) {
		writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
		return store.Account{}, "", false
	}
	if _, err := s.ownedGroup(r, acc.ID, groupID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Gruppe nicht gefunden")
			return store.Account{}, "", false
		}
		internal(w, err)
		return store.Account{}, "", false
	}
	return acc, groupID, true
}

func (s *Server) planID(w http.ResponseWriter, r *http.Request, accountID, groupID, periodID string) (store.Schedule, string, bool) {
	sch, err := s.store.Schedule(r.Context(), accountID, groupID)
	if err != nil {
		writePlanStoreErr(w, err)
		return store.Schedule{}, "", false
	}
	if periodID == "" {
		return sch, sch.Standing.ID, true
	}
	if !validID(periodID) {
		writeErr(w, http.StatusNotFound, "Zeitraum nicht gefunden")
		return store.Schedule{}, "", false
	}
	for _, period := range sch.Periods {
		if period.ID == periodID {
			return sch, period.ID, true
		}
	}
	writeErr(w, http.StatusNotFound, "Zeitraum nicht gefunden")
	return store.Schedule{}, "", false
}

func (s *Server) writeWindow(w http.ResponseWriter, r *http.Request, status int, window store.PlanWindow) {
	rows, err := s.store.LoopForWindow(r.Context(), window.ID)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, status, windowJSON(window, rowsToItems(rows)))
}

func writePlanStoreErr(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "Nicht gefunden")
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
	case errors.Is(err, store.ErrTooManyPeriods):
		writeErr(w, http.StatusBadRequest, "Zu viele Zeiträume")
		return true
	case errors.Is(err, store.ErrDay):
		writeErr(w, http.StatusBadRequest, "Der Tag hat keine eigene Schleife")
		return true
	case errors.Is(err, store.ErrDate):
		writeErr(w, http.StatusBadRequest, "Datum ist ungültig")
		return true
	case errors.Is(err, store.ErrPlaylistName):
		writeErr(w, http.StatusConflict, "Diesen Namen trägt schon eine Schleife")
		return true
	case errors.Is(err, store.ErrPlaylistKept):
		writeErr(w, http.StatusBadRequest, "Diese Schleife ist die Vorgabe eines Plans")
		return true
	case errors.Is(err, store.ErrTooManyPlaylists):
		writeErr(w, http.StatusBadRequest, "Zu viele Schleifen")
		return true
	default:
		internal(w, err)
		return true
	}
}

func editorSchedule(groupID string, sch store.Schedule) map[string]any {
	periods := make([]any, 0, len(sch.Periods))
	for _, period := range sch.Periods {
		periods = append(periods, periodEditor(period, sch))
	}
	return map[string]any{
		"group_id": groupID,
		"timezone": domain.DefaultTimezone,
		"days":     editorDays(sch.Standing.ID, sch),
		"periods":  periods,
	}
}

func periodEditor(period store.Plan, sch store.Schedule) map[string]any {
	return map[string]any{
		"id":    period.ID,
		"name":  period.Name,
		"start": period.StartDate,
		"end":   period.EndDate,
		"items": rowsToItems(sch.PlanLoops[period.ID]),
		"days":  editorDays(period.ID, sch),
	}
}

func editorDays(planID string, sch store.Schedule) []any {
	out := make([]any, 0)
	for day := 0; day < 7; day++ {
		mode := ""
		for _, row := range sch.Days {
			if row.PlanID == planID && row.Weekday == day {
				mode = row.Mode
			}
		}
		if mode == "" {
			continue
		}
		out = append(out, dayEditor(planID, day, sch))
	}
	return out
}

func dayEditor(planID string, weekday int, sch store.Schedule) map[string]any {
	name, _ := schedule.WeekdayName(weekday)
	mode := ""
	for _, row := range sch.Days {
		if row.PlanID == planID && row.Weekday == weekday {
			mode = row.Mode
		}
	}
	windows := make([]any, 0)
	for _, window := range sch.Windows {
		if window.PlanID == planID && window.Weekday == weekday {
			windows = append(windows, windowJSON(window, rowsToItems(sch.WindowLoops[window.ID])))
		}
	}
	return map[string]any{
		"weekday": name,
		"mode":    mode,
		"items":   rowsToItems(sch.DayLoops[store.DayKey(planID, weekday)]),
		"windows": windows,
	}
}

func windowJSON(window store.PlanWindow, items []itemJSON) map[string]any {
	name, _ := schedule.WeekdayName(window.Weekday)
	return map[string]any{
		"id":      window.ID,
		"weekday": name,
		"name":    window.Name,
		"start":   schedule.FormatClock(window.StartMinute),
		"end":     schedule.FormatClock(window.EndMinute),
		"items":   items,
	}
}

func playbackSchedule(sch store.Schedule, orientation string) map[string]any {
	body := resolvedWeek(sch, sch.Standing.ID, sch.Standard, orientation)
	periods := make([]any, 0, len(sch.Periods))
	for _, period := range sch.Periods {
		week := resolvedWeek(sch, period.ID, sch.PlanLoops[period.ID], orientation)
		periods = append(periods, map[string]any{
			"id":    period.ID,
			"start": period.StartDate,
			"end":   period.EndDate,
			"loop":  week["loop"],
			"days":  week["days"],
		})
	}
	body["periods"] = periods
	return body
}

func resolvedWeek(sch store.Schedule, planID string, standard []store.LoopRow, orientation string) map[string]any {
	days, from := resolvePlan(sch, planID)
	outDays := make([]any, 0)
	for i, day := range days {
		if day.Mode != schedule.ModeOwn || from[i] < 0 {
			continue
		}
		name, _ := schedule.WeekdayName(i)
		windows := make([]any, 0, len(day.Windows))
		for _, window := range day.Windows {
			windows = append(windows, map[string]any{
				"id":    window.ID,
				"start": schedule.FormatClock(window.StartMinute),
				"end":   schedule.FormatClock(window.EndMinute),
				"loop":  rowsToPlayback(sch.WindowLoops[window.ID], orientation),
			})
		}
		outDays = append(outDays, map[string]any{
			"weekday": name,
			"loop":    rowsToPlayback(sch.DayLoops[store.DayKey(planID, from[i])], orientation),
			"windows": windows,
		})
	}
	return map[string]any{
		"loop": rowsToPlayback(standard, orientation),
		"days": outDays,
	}
}

func resolvePlan(sch store.Schedule, planID string) ([7]schedule.Day, [7]int) {
	var days [7]schedule.Day
	for _, day := range sch.Days {
		if day.PlanID != planID || day.Weekday < 0 || day.Weekday > 6 {
			continue
		}
		days[day.Weekday].Mode = day.Mode
	}
	for _, window := range sch.Windows {
		if window.PlanID != planID || window.Weekday < 0 || window.Weekday > 6 {
			continue
		}
		days[window.Weekday].Windows = append(days[window.Weekday].Windows, schedule.Window{
			ID:          window.ID,
			StartMinute: window.StartMinute,
			EndMinute:   window.EndMinute,
		})
	}
	return schedule.Resolve(days)
}

type playing struct {
	source   string
	windowID string
	periodID string
	rows     []store.LoopRow
}

func playingNow(sch store.Schedule, at time.Time, loc *time.Location) playing {
	planID := sch.Standing.ID
	standard := sch.Standard
	source := "standard"
	periodID := ""
	var periods []schedule.Period
	for _, period := range sch.Periods {
		start, errS := schedule.ParseDate(period.StartDate)
		end, errE := schedule.ParseDate(period.EndDate)
		if errS != nil || errE != nil {
			continue
		}
		periods = append(periods, schedule.Period{ID: period.ID, Start: start, End: end})
	}
	if id, ok := schedule.PickPeriod(periods, schedule.Civil(at, loc)); ok {
		planID = id
		standard = sch.PlanLoops[id]
		source = "period"
		periodID = id
	}
	days, from := resolvePlan(sch, planID)
	index := schedule.WeekdayIndex(at, loc)
	if days[index].Mode != schedule.ModeOwn || from[index] < 0 {
		return playing{source: source, periodID: periodID, rows: standard}
	}
	if id, ok := schedule.ActiveWindow(days[index].Windows, schedule.MinuteOf(at, loc)); ok {
		return playing{source: "window", windowID: id, periodID: periodID, rows: sch.WindowLoops[id]}
	}
	return playing{source: "day", periodID: periodID, rows: sch.DayLoops[store.DayKey(planID, from[index])]}
}
