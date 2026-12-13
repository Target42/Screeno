package api

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"screeno/server/internal/domain"
	"screeno/server/internal/schedule"
	"screeno/server/internal/store"
)

type mediaCard struct {
	ID       string
	Name     string
	Preview  string
	Width    int
	Height   int
	Portrait bool
}

type loopCard struct {
	Index   int
	Name    string
	Preview string
	Seconds int
	First   bool
	Last    bool
}

type customerPlayback struct {
	UploadAction string
	LoopAction   string
	GroupName    string
	Media        []mediaCard
	Loop         []loopCard
	Schedule     scheduleView
}

type scheduleView struct {
	Standing planCard
	Periods  []planCard
}

type planCard struct {
	ID     string
	Name   string
	Start  string
	End    string
	Days   []dayCard
	Editor loopEditor
}

type dayCard struct {
	CSRF       string
	LoopAction string
	PlanID     string
	Weekday    int
	Label      string
	Mode       string
	Open       bool
	Windows    []windowCard
	Media      []mediaCard
	Editor     loopEditor
}

type windowCard struct {
	ID     string
	Name   string
	Start  string
	End    string
	Editor loopEditor
}

type loopEditor struct {
	CSRF       string
	Action     string
	Target     string
	PlanID     string
	Weekday    int
	WindowID   string
	Items      []loopCard
	Media      []mediaCard
	Empty      string
	ClearLabel string
}

var weekdayLabels = []string{"Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag", "Sonntag"}

func (s *Server) uploadOwn(w http.ResponseWriter, r *http.Request) {
	acc, err := s.currentAccount(r)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if acc.Role != store.RoleCustomer {
		s.render(w, r, http.StatusForbidden, page{
			Kind: "message", Title: "Berechtigung", Error: "Bilder gehören zu einem Kundenkonto",
		})
		return
	}
	s.receiveImage(w, r, acc, "/bilder")
}

func (s *Server) uploadCustomer(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminOnly(w, r); !ok {
		return
	}
	owner, ok := s.customerFromPath(w, r)
	if !ok {
		return
	}
	s.receiveImage(w, r, owner, "/kunden/"+owner.ID+"/bilder")
}

func (s *Server) loopOwn(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	acc, err := s.currentAccount(r)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if acc.Role != store.RoleCustomer {
		s.render(w, r, http.StatusForbidden, page{
			Kind: "message", Title: "Berechtigung", Error: "Die Schleife gehört zu einem Kundenkonto",
		})
		return
	}
	s.editLoop(w, r, acc, "/schleife?hinweis=schleife")
}

func (s *Server) loopCustomer(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	if _, ok := s.adminOnly(w, r); !ok {
		return
	}
	owner, ok := s.customerFromPath(w, r)
	if !ok {
		return
	}
	s.editLoop(w, r, owner, "/kunden/"+owner.ID+"/schleife?hinweis=schleife")
}

func (s *Server) receiveImage(w http.ResponseWriter, r *http.Request, owner store.Account, dest string) {
	const maxFiles = 12
	r.Body = http.MaxBytesReader(w, r.Body, int64(maxFiles)*domain.MaxImageBytes+1<<20)
	if err := r.ParseMultipartForm(domain.MaxImageBytes); err != nil {
		s.showDevices(w, r, owner, "", "Datei fehlt oder ist zu groß", "", http.StatusBadRequest, nil)
		return
	}
	if !csrfOK(r) {
		s.render(w, r, http.StatusBadRequest, page{Kind: "message", Title: "Eingabe", Error: "Ungültige Eingabe"})
		return
	}
	var headers []*multipart.FileHeader
	if r.MultipartForm != nil {
		headers = r.MultipartForm.File["file"]
	}
	if len(headers) == 0 {
		s.showDevices(w, r, owner, "", "Datei fehlt", "", http.StatusBadRequest, nil)
		return
	}
	if len(headers) > maxFiles {
		s.showDevices(w, r, owner, "", "Zu viele Dateien auf einmal", "", http.StatusBadRequest, nil)
		return
	}
	saved := 0
	failMsg := ""
	for _, header := range headers {
		file, err := header.Open()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		data, err := io.ReadAll(io.LimitReader(file, domain.MaxImageBytes+1))
		file.Close()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if _, err := s.saveUpload(r.Context(), owner.ID, header.Filename, data); err != nil {
			if !isMediaErr(err) {
				s.fail(w, r, err)
				return
			}
			if failMsg == "" {
				failMsg = mediaMessage(err)
			}
			continue
		}
		saved++
	}
	if saved == 0 {
		if failMsg == "" {
			failMsg = "Datei fehlt"
		}
		s.showDevices(w, r, owner, "", failMsg, "", http.StatusBadRequest, nil)
		return
	}
	key := "bild"
	if failMsg != "" {
		key = "teil"
	} else if saved > 1 {
		key = "bilder"
	}
	http.Redirect(w, r, dest+"?hinweis="+key, http.StatusSeeOther)
}

func (s *Server) editLoop(w http.ResponseWriter, r *http.Request, owner store.Account, dest string) {
	group, err := s.store.DefaultGroup(r.Context(), owner.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch r.FormValue("op") {
	case "mode", "window", "window-delete", "period", "period-save", "period-delete":
		s.editPlan(w, r, owner, group.ID, dest)
		return
	}
	if r.FormValue("target") != "" {
		s.editOwnedLoop(w, r, owner, group.ID, dest)
		return
	}
	rows, err := s.store.Loop(r.Context(), group.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	drafts, msg := nextLoop(rows, r)
	if msg != "" {
		s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
		return
	}
	err = s.store.ReplaceLoop(r.Context(), owner.ID, group.ID, drafts)
	if err != nil {
		if errors.Is(err, store.ErrMediaOwner) {
			s.showDevices(w, r, owner, "", "Medium gehört nicht zu diesem Account", "", http.StatusBadRequest, nil)
			return
		}
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (s *Server) customerPlayback(r *http.Request, owner store.Account) (customerPlayback, error) {
	group, err := s.store.DefaultGroup(r.Context(), owner.ID)
	if err != nil {
		return customerPlayback{}, err
	}
	list, err := s.store.MediaByAccount(r.Context(), owner.ID)
	if err != nil {
		return customerPlayback{}, err
	}
	rows, err := s.store.Loop(r.Context(), group.ID)
	if err != nil {
		return customerPlayback{}, err
	}
	sch, err := s.store.Schedule(r.Context(), owner.ID, group.ID)
	if err != nil {
		return customerPlayback{}, err
	}
	names := make(map[string]string, len(list))
	for _, m := range list {
		names[m.ID] = m.OriginalName
	}
	prefix := ""
	if viewer, err := s.currentAccount(r); err == nil && viewer.Role == store.RoleAdmin {
		prefix = "/kunden/" + owner.ID
	}
	out := customerPlayback{
		UploadAction: prefix + "/medien",
		LoopAction:   prefix + "/schleife",
		GroupName:    group.Name,
		Media:        make([]mediaCard, 0, len(list)),
		Loop:         make([]loopCard, 0, len(rows)),
	}
	for _, m := range list {
		out.Media = append(out.Media, mediaCard{
			ID:       m.ID,
			Name:     m.OriginalName,
			Preview:  "/medien/" + m.ID,
			Width:    m.SourceWidth,
			Height:   m.SourceHeight,
			Portrait: m.PortraitPath != "",
		})
	}
	last := len(rows) - 1
	for i, row := range rows {
		name := names[row.MediaID]
		if name == "" {
			name = "Bild"
		}
		out.Loop = append(out.Loop, loopCard{
			Index:   i,
			Name:    name,
			Preview: "/medien/" + row.MediaID,
			Seconds: row.DurationSeconds,
			First:   i == 0,
			Last:    i == last,
		})
	}
	out.Schedule = scheduleCards(sch, names, out.Media, out.LoopAction)
	return out, nil
}

func (s *Server) editPlan(w http.ResponseWriter, r *http.Request, owner store.Account, groupID, dest string) {
	msg := ""
	var err error
	switch r.FormValue("op") {
	case "mode":
		planID, weekday, okMsg := formPlanDay(r)
		mode, modeMsg := formMode(r.FormValue("mode"))
		if okMsg != "" {
			msg = okMsg
		} else if modeMsg != "" {
			msg = modeMsg
		} else {
			err = s.store.SetDayMode(r.Context(), owner.ID, planID, weekday, mode)
		}
	case "window":
		planID, weekday, dayMsg := formPlanDay(r)
		name, nameMsg := formName(r.FormValue("name"))
		start, end, clockMsg := formClock(r.FormValue("start"), r.FormValue("end"))
		item, itemMsg := formSpot(r)
		switch {
		case dayMsg != "":
			msg = dayMsg
		case nameMsg != "":
			msg = nameMsg
		case clockMsg != "":
			msg = clockMsg
		case itemMsg != "":
			msg = itemMsg
		default:
			_, err = s.store.CreatePlanWindow(r.Context(), owner.ID, store.PlanWindow{
				PlanID: planID, Name: name, Weekday: weekday, StartMinute: start, EndMinute: end,
			}, []store.LoopDraft{item})
		}
	case "window-delete":
		id := strings.TrimSpace(r.FormValue("window_id"))
		if !validID(id) {
			msg = "Nicht gefunden"
		} else {
			err = s.store.DeletePlanWindow(r.Context(), owner.ID, groupID, id)
		}
	case "period":
		name, start, end, periodMsg := formPeriod(r)
		if periodMsg != "" {
			msg = periodMsg
		} else {
			_, err = s.store.CreatePeriod(r.Context(), owner.ID, store.Plan{
				GroupID: groupID, Name: name, StartDate: start, EndDate: end,
			}, nil)
		}
	case "period-save":
		planID := strings.TrimSpace(r.FormValue("plan_id"))
		name, start, end, periodMsg := formPeriod(r)
		if !validID(planID) {
			msg = "Nicht gefunden"
		} else if periodMsg != "" {
			msg = periodMsg
		} else {
			_, err = s.store.UpdatePeriod(r.Context(), owner.ID, store.Plan{
				ID: planID, GroupID: groupID, Name: name, StartDate: start, EndDate: end,
			}, nil, false)
		}
	case "period-delete":
		planID := strings.TrimSpace(r.FormValue("plan_id"))
		if !validID(planID) {
			msg = "Nicht gefunden"
		} else {
			err = s.store.DeletePeriod(r.Context(), owner.ID, groupID, planID)
		}
	default:
		msg = "Ungültige Eingabe"
	}
	if msg == "" && err != nil {
		msg = planMessage(err)
		if msg == "" {
			s.fail(w, r, err)
			return
		}
	}
	if msg != "" {
		s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (s *Server) editOwnedLoop(w http.ResponseWriter, r *http.Request, owner store.Account, groupID, dest string) {
	sch, err := s.store.Schedule(r.Context(), owner.ID, groupID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	target := r.FormValue("target")
	var rows []store.LoopRow
	switch target {
	case "day":
		planID, weekday, msg := formPlanDay(r)
		if msg != "" {
			s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
			return
		}
		rows = sch.DayLoops[store.DayKey(planID, weekday)]
	case "window":
		id := strings.TrimSpace(r.FormValue("window_id"))
		if !validID(id) || windowByID(sch, id) == nil {
			s.showDevices(w, r, owner, "", "Nicht gefunden", "", http.StatusBadRequest, nil)
			return
		}
		rows = sch.WindowLoops[id]
	case "period":
		planID := strings.TrimSpace(r.FormValue("plan_id"))
		if !validID(planID) || periodByID(sch, planID) == nil {
			s.showDevices(w, r, owner, "", "Nicht gefunden", "", http.StatusBadRequest, nil)
			return
		}
		rows = sch.PlanLoops[planID]
	default:
		s.showDevices(w, r, owner, "", "Ungültige Eingabe", "", http.StatusBadRequest, nil)
		return
	}
	drafts, msg := nextLoop(rows, r)
	if msg != "" {
		s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
		return
	}
	switch target {
	case "day":
		planID, weekday, _ := formPlanDay(r)
		err = s.store.ReplaceDayLoop(r.Context(), owner.ID, planID, weekday, drafts)
	case "window":
		current := windowByID(sch, strings.TrimSpace(r.FormValue("window_id")))
		_, err = s.store.UpdatePlanWindow(r.Context(), owner.ID, groupID, store.PlanWindow{
			ID: current.ID, Name: current.Name, StartMinute: current.StartMinute, EndMinute: current.EndMinute,
		}, drafts)
	case "period":
		err = s.store.ReplacePlanLoop(r.Context(), owner.ID, strings.TrimSpace(r.FormValue("plan_id")), drafts)
	}
	if err != nil {
		msg = planMessage(err)
		if msg == "" {
			s.fail(w, r, err)
			return
		}
		s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func nextLoop(rows []store.LoopRow, r *http.Request) ([]store.LoopDraft, string) {
	drafts := make([]store.LoopDraft, 0, len(rows))
	for _, row := range rows {
		drafts = append(drafts, store.LoopDraft{MediaID: row.MediaID, DurationSeconds: row.DurationSeconds})
	}
	switch r.FormValue("op") {
	case "add":
		id := strings.TrimSpace(r.FormValue("media_id"))
		if !validID(id) {
			return nil, "Medium nicht gefunden"
		}
		seconds, msg := spotSeconds(r.FormValue("seconds"))
		if msg != "" {
			return nil, msg
		}
		if len(drafts) >= domain.MaxLoopItems {
			return nil, "Schleife ist zu lang"
		}
		return append(drafts, store.LoopDraft{MediaID: id, DurationSeconds: seconds}), ""
	case "remove":
		i, ok := formIndex(r, len(drafts))
		if !ok {
			return nil, "Eintrag nicht gefunden"
		}
		return append(drafts[:i], drafts[i+1:]...), ""
	case "up":
		i, ok := formIndex(r, len(drafts))
		if !ok || i == 0 {
			return nil, "Eintrag nicht gefunden"
		}
		drafts[i], drafts[i-1] = drafts[i-1], drafts[i]
		return drafts, ""
	case "down":
		i, ok := formIndex(r, len(drafts))
		if !ok || i == len(drafts)-1 {
			return nil, "Eintrag nicht gefunden"
		}
		drafts[i], drafts[i+1] = drafts[i+1], drafts[i]
		return drafts, ""
	case "duration":
		i, ok := formIndex(r, len(drafts))
		if !ok {
			return nil, "Eintrag nicht gefunden"
		}
		seconds, msg := spotSeconds(r.FormValue("seconds"))
		if msg != "" {
			return nil, msg
		}
		drafts[i].DurationSeconds = seconds
		return drafts, ""
	case "clear":
		return []store.LoopDraft{}, ""
	default:
		return nil, "Ungültige Eingabe"
	}
}

func formIndex(r *http.Request, n int) (int, bool) {
	i, err := strconv.Atoi(strings.TrimSpace(r.FormValue("index")))
	if err != nil || i < 0 || i >= n {
		return 0, false
	}
	return i, true
}

func spotSeconds(raw string) (int, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.DefaultSpotSeconds, ""
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > domain.MaxSpotSeconds {
		return 0, "Spot ist länger als 30 Sekunden oder kürzer als eine Sekunde"
	}
	return n, ""
}

func formPlanDay(r *http.Request) (string, int, string) {
	planID := strings.TrimSpace(r.FormValue("plan_id"))
	if !validID(planID) {
		return "", 0, "Nicht gefunden"
	}
	weekday, err := strconv.Atoi(strings.TrimSpace(r.FormValue("weekday")))
	if err != nil || weekday < 0 || weekday > 6 {
		return "", 0, "Wochentag fehlt oder ist ungültig"
	}
	return planID, weekday, ""
}

func formMode(raw string) (string, string) {
	switch strings.TrimSpace(raw) {
	case "":
		return "", ""
	case schedule.ModeOwn, schedule.ModePrevious:
		return strings.TrimSpace(raw), ""
	default:
		return "", "Ungültige Eingabe"
	}
}

func formName(raw string) (string, string) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return "", "Name fehlt oder ist zu lang"
	}
	return name, ""
}

func formClock(startRaw, endRaw string) (int, int, string) {
	start, err := schedule.ParseClock(strings.TrimSpace(startRaw))
	if err != nil {
		return 0, 0, "Uhrzeit ist ungültig"
	}
	end, err := schedule.ParseClock(strings.TrimSpace(endRaw))
	if err != nil {
		return 0, 0, "Uhrzeit ist ungültig"
	}
	start, end, err = schedule.Normalize(start, end)
	if errors.Is(err, schedule.ErrEmpty) {
		return 0, 0, "Zeitfenster ist leer"
	}
	if errors.Is(err, schedule.ErrSameDay) {
		return 0, 0, "Zeitfenster endet am selben Tag"
	}
	if err != nil {
		return 0, 0, "Uhrzeit ist ungültig"
	}
	return start, end, ""
}

func formPeriod(r *http.Request) (string, string, string, string) {
	name, msg := formName(r.FormValue("name"))
	if msg != "" {
		return "", "", "", msg
	}
	start := strings.TrimSpace(r.FormValue("start"))
	end := strings.TrimSpace(r.FormValue("end"))
	if _, _, err := schedule.DateRange(start, end); err != nil {
		return "", "", "", "Datum ist ungültig"
	}
	return name, start, end, ""
}

func formSpot(r *http.Request) (store.LoopDraft, string) {
	id := strings.TrimSpace(r.FormValue("media_id"))
	if !validID(id) {
		return store.LoopDraft{}, "Medium nicht gefunden"
	}
	seconds, msg := spotSeconds(r.FormValue("seconds"))
	if msg != "" {
		return store.LoopDraft{}, msg
	}
	return store.LoopDraft{MediaID: id, DurationSeconds: seconds}, ""
}

func planMessage(err error) string {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "Nicht gefunden"
	case errors.Is(err, store.ErrMediaOwner):
		return "Medium gehört nicht zu diesem Account"
	case errors.Is(err, store.ErrOverlap):
		return "Zeitfenster überschneidet sich mit einem anderen"
	case errors.Is(err, store.ErrTooMany):
		return "Zu viele Zeitfenster"
	case errors.Is(err, store.ErrTooManyPeriods):
		return "Zu viele Zeiträume"
	case errors.Is(err, store.ErrDay):
		return "Der Tag hat keine eigene Schleife"
	case errors.Is(err, store.ErrDate):
		return "Datum ist ungültig"
	default:
		return ""
	}
}

func windowByID(sch store.Schedule, id string) *store.PlanWindow {
	for i := range sch.Windows {
		if sch.Windows[i].ID == id {
			return &sch.Windows[i]
		}
	}
	return nil
}

func periodByID(sch store.Schedule, id string) *store.Plan {
	for i := range sch.Periods {
		if sch.Periods[i].ID == id {
			return &sch.Periods[i]
		}
	}
	return nil
}

func scheduleCards(sch store.Schedule, names map[string]string, media []mediaCard, action string) scheduleView {
	periods := make([]planCard, 0, len(sch.Periods))
	for _, period := range sch.Periods {
		periods = append(periods, planCards(period, sch, names, media, action, false))
	}
	return scheduleView{
		Standing: planCards(sch.Standing, sch, names, media, action, true),
		Periods:  periods,
	}
}

func planCards(plan store.Plan, sch store.Schedule, names map[string]string, media []mediaCard, action string, standing bool) planCard {
	modes := map[int]string{}
	for _, day := range sch.Days {
		if day.PlanID == plan.ID {
			modes[day.Weekday] = day.Mode
		}
	}
	days := make([]dayCard, 7)
	for weekday := 0; weekday < 7; weekday++ {
		var windows []windowCard
		for _, window := range sch.Windows {
			if window.PlanID != plan.ID || window.Weekday != weekday {
				continue
			}
			windows = append(windows, windowCard{
				ID:    window.ID,
				Name:  window.Name,
				Start: schedule.FormatClock(window.StartMinute),
				End:   schedule.FormatClock(window.EndMinute),
				Editor: ownedEditor(action, "window", plan.ID, weekday, window.ID, sch.WindowLoops[window.ID], names, media,
					"Die Uhrzeit hat noch kein Bild.", "Uhrzeit leeren"),
			})
		}
		mode := modes[weekday]
		days[weekday] = dayCard{
			LoopAction: action,
			PlanID:     plan.ID,
			Weekday:    weekday,
			Label:      weekdayLabels[weekday],
			Mode:       mode,
			Open:       mode == schedule.ModeOwn,
			Windows:    windows,
			Media:      media,
			Editor: ownedEditor(action, "day", plan.ID, weekday, "", sch.DayLoops[store.DayKey(plan.ID, weekday)], names, media,
				"Noch kein Bild an diesem Tag.", "Tagesschleife leeren"),
		}
	}
	card := planCard{ID: plan.ID, Name: plan.Name, Start: plan.StartDate, End: plan.EndDate, Days: days}
	if !standing {
		card.Editor = ownedEditor(action, "period", plan.ID, 0, "", sch.PlanLoops[plan.ID], names, media,
			"Die Standard-Schleife dieses Zeitraums ist leer.", "Standard-Schleife leeren")
	}
	return card
}

func ownedEditor(action, target, planID string, weekday int, windowID string, rows []store.LoopRow, names map[string]string, media []mediaCard, empty, clear string) loopEditor {
	return loopEditor{
		Action:     action,
		Target:     target,
		PlanID:     planID,
		Weekday:    weekday,
		WindowID:   windowID,
		Items:      loopCards(rows, names),
		Media:      media,
		Empty:      empty,
		ClearLabel: clear,
	}
}

func loopCards(rows []store.LoopRow, names map[string]string) []loopCard {
	out := make([]loopCard, 0, len(rows))
	last := len(rows) - 1
	for i, row := range rows {
		name := names[row.MediaID]
		if name == "" {
			name = "Bild"
		}
		out = append(out, loopCard{
			Index:   i,
			Name:    name,
			Preview: "/medien/" + row.MediaID,
			Seconds: row.DurationSeconds,
			First:   i == 0,
			Last:    i == last,
		})
	}
	return out
}

func (view *scheduleView) stamp(csrf string) {
	view.Standing.stamp(csrf)
	for i := range view.Periods {
		view.Periods[i].stamp(csrf)
	}
}

func (card *planCard) stamp(csrf string) {
	card.Editor.CSRF = csrf
	for i := range card.Days {
		card.Days[i].CSRF = csrf
		card.Days[i].Editor.CSRF = csrf
		for j := range card.Days[i].Windows {
			card.Days[i].Windows[j].Editor.CSRF = csrf
		}
	}
}
