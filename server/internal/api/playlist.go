package api

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"screeno/server/internal/domain"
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
}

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
	return out, nil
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
