package api

import (
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"screeno/server/internal/display"
	"screeno/server/internal/domain"
	"screeno/server/internal/schedule"
	"screeno/server/internal/store"
)

//go:embed templates/pages.html templates/logo.svg
var templateFS embed.FS

var pageTmpl = template.Must(template.ParseFS(templateFS, "templates/pages.html"))

func serveLogo(w http.ResponseWriter, r *http.Request) {
	b, err := templateFS.ReadFile("templates/logo.svg")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(b)
}

const csrfCookie = "screeno_csrf"

type page struct {
	Kind           string
	Title          string
	CSRF           string
	Error          string
	Notice         string
	Who            string
	IsAdmin        bool
	FormName       string
	FormEmail      string
	Code           string
	Action         string
	Focus          customerRow
	Customers      []customerRow
	Devices        []deviceRow
	AdsAction      string
	TradeID        string
	TradeGroups    []tradeGroupView
	BlockMode      string
	Blocks         []choice
	Wants          []choice
	Excludes       []choice
	OwnGroup       string
	BlockSummary   string
	WantSummary    string
	ExcludeSummary string
	AdsDialog      string
	MenuBase       string
	Section        string
	UploadAction   string
	LandW          int
	LandH          int
	PortW          int
	PortH          int
	LoopAction     string
	GroupName      string
	Media          []mediaCard
	Loop           []loopCard
	Schedule       scheduleView
}

type customerRow struct {
	ID    string
	Name  string
	Email string
}

type deviceRow struct {
	ID          string
	Group       string
	Orientation string
	Size        string
	Version     string
	Seen        string
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if acc, err := s.currentAccount(r); err == nil {
		if acc.Role == store.RoleAdmin {
			s.showCustomers(w, r, "", "", "", http.StatusOK)
			return
		}
		target := "/geraete"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	n, err := s.store.AdminCount(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n == 0 {
		s.render(w, r, http.StatusOK, page{Kind: "setup", Title: "Einrichtung"})
		return
	}
	s.render(w, r, http.StatusOK, page{Kind: "login", Title: "Anmelden"})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	n, err := s.store.AdminCount(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n > 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	email := normEmail(r.FormValue("email"))
	name := strings.TrimSpace(r.FormValue("name"))
	password := r.FormValue("password")
	if msg := accountProblems(email, password, name); msg != "" {
		s.render(w, r, http.StatusBadRequest, page{
			Kind: "setup", Title: "Einrichtung", Error: msg, FormName: name, FormEmail: email,
		})
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	acc, err := s.store.CreateAdmin(r.Context(), email, hash, name, s.now())
	if errors.Is(err, store.ErrAdminExists) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if errors.Is(err, store.ErrEmailTaken) {
		s.render(w, r, http.StatusConflict, page{
			Kind: "setup", Title: "Einrichtung", Error: "E-Mail ist bereits registriert",
			FormName: name, FormEmail: email,
		})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.issueSession(w, r, acc.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	email := normEmail(r.FormValue("email"))
	acc, err := s.checkPassword(r, email, r.FormValue("password"))
	if errors.Is(err, errUnauth) {
		s.render(w, r, http.StatusUnauthorized, page{
			Kind: "login", Title: "Anmelden", Error: "E-Mail oder Passwort ist falsch", FormEmail: email,
		})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.issueSession(w, r, acc.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.store.DeleteSession(r.Context(), c.Value); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	clearCookie(w, sessionCookie)
	clearCookie(w, csrfCookie)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) createCustomer(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	if _, ok := s.adminOnly(w, r); !ok {
		return
	}
	email := normEmail(r.FormValue("email"))
	name := strings.TrimSpace(r.FormValue("name"))
	password := r.FormValue("password")
	if msg := accountProblems(email, password, name); msg != "" {
		s.showCustomers(w, r, msg, name, email, http.StatusBadRequest)
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	acc, err := s.store.CreateAccount(r.Context(), email, hash, name, s.now())
	if errors.Is(err, store.ErrEmailTaken) {
		s.showCustomers(w, r, "E-Mail ist bereits registriert", name, email, http.StatusConflict)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/kunden/"+acc.ID+"/geraete?hinweis=konto", http.StatusSeeOther)
}

func (s *Server) customerPage(w http.ResponseWriter, r *http.Request) {
	viewer, err := s.currentAccount(r)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	id := r.PathValue("id")
	if viewer.Role != store.RoleAdmin {
		if validID(id) && viewer.ID == id {
			http.Redirect(w, r, withQuery("/geraete", r.URL.RawQuery), http.StatusSeeOther)
			return
		}
		s.missingCustomer(w, r)
		return
	}
	if _, ok := s.customerFromPath(w, r); !ok {
		return
	}
	http.Redirect(w, r, withQuery("/kunden/"+id+"/geraete", r.URL.RawQuery), http.StatusSeeOther)
}

func (s *Server) ownArea(w http.ResponseWriter, r *http.Request) {
	acc, err := s.currentAccount(r)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if acc.Role != store.RoleCustomer {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.showDevices(w, r, acc, hint(r), "", "", http.StatusOK, nil)
}

func (s *Server) customerArea(w http.ResponseWriter, r *http.Request) {
	viewer, err := s.currentAccount(r)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	id := r.PathValue("id")
	if viewer.Role != store.RoleAdmin {
		if validID(id) && viewer.ID == id {
			http.Redirect(w, r, withQuery("/"+accountSection(r.URL.Path), r.URL.RawQuery), http.StatusSeeOther)
			return
		}
		s.missingCustomer(w, r)
		return
	}
	owner, ok := s.customerFromPath(w, r)
	if !ok {
		return
	}
	s.showDevices(w, r, owner, hint(r), "", "", http.StatusOK, nil)
}

func (s *Server) pairOwn(w http.ResponseWriter, r *http.Request) {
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
			Kind: "message", Title: "Berechtigung", Error: "Geräte werden einem Kundenkonto zugeordnet",
		})
		return
	}
	s.finishPair(w, r, acc, r.FormValue("code"), "/geraete?hinweis=gekoppelt")
}

func (s *Server) pairCustomer(w http.ResponseWriter, r *http.Request) {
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
	s.finishPair(w, r, owner, r.FormValue("code"), "/kunden/"+owner.ID+"/geraete?hinweis=gekoppelt")
}

func (s *Server) finishPair(w http.ResponseWriter, r *http.Request, owner store.Account, code, dest string) {
	if _, err := s.pairInto(r.Context(), owner.ID, code); err != nil {
		status, msg, ok := pairFailure(err)
		if !ok {
			s.fail(w, r, err)
			return
		}
		s.showDevices(w, r, owner, "", msg, code, status, nil)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (s *Server) adminOnly(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	acc, err := s.currentAccount(r)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return store.Account{}, false
	}
	if acc.Role != store.RoleAdmin {
		s.render(w, r, http.StatusForbidden, page{
			Kind: "message", Title: "Berechtigung", Error: "Dafür fehlt die Berechtigung",
		})
		return store.Account{}, false
	}
	return acc, true
}

func (s *Server) customerFromPath(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	id := r.PathValue("id")
	if !validID(id) {
		s.missingCustomer(w, r)
		return store.Account{}, false
	}
	acc, err := s.store.Account(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && acc.Role != store.RoleCustomer) {
		s.missingCustomer(w, r)
		return store.Account{}, false
	}
	if err != nil {
		s.fail(w, r, err)
		return store.Account{}, false
	}
	return acc, true
}

func (s *Server) missingCustomer(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusNotFound, page{Kind: "message", Title: "Kunde", Error: "Kunde nicht gefunden"})
}

func (s *Server) showCustomers(w http.ResponseWriter, r *http.Request, errText, name, email string, status int) {
	list, err := s.store.Customers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows := make([]customerRow, 0, len(list))
	for _, acc := range list {
		rows = append(rows, customerRow{ID: acc.ID, Name: acc.Name, Email: acc.Email})
	}
	s.render(w, r, status, page{
		Kind: "customers", Title: "Kunden", Error: errText,
		FormName: name, FormEmail: email, Customers: rows,
	})
}

func (s *Server) showDevices(w http.ResponseWriter, r *http.Request, owner store.Account, notice, errText, code string, status int, draft *adsDraft) {
	rows, err := s.deviceRows(r, owner.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	saved, err := s.store.Ads(r.Context(), owner.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view := newAdsView(saved, draft)
	play, err := s.customerPlayback(r, owner)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	landW, landH, portW, portH, err := s.framesFor(r.Context(), owner.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	action := "/koppeln"
	adsAction := "/werbung"
	menu := ""
	if viewer, err := s.currentAccount(r); err == nil && viewer.Role == store.RoleAdmin {
		action = "/kunden/" + owner.ID + "/koppeln"
		adsAction = "/kunden/" + owner.ID + "/werbung"
		menu = "/kunden/" + owner.ID
	}
	s.render(w, r, status, page{
		Kind: "devices", Title: owner.Name, Notice: notice, Error: errText, Code: code, Action: action,
		Focus:          customerRow{ID: owner.ID, Name: owner.Name, Email: owner.Email},
		Devices:        rows,
		AdsAction:      adsAction,
		TradeID:        view.TradeID,
		TradeGroups:    view.TradeGroups,
		BlockMode:      view.BlockMode,
		Blocks:         view.Blocks,
		Wants:          view.Wants,
		Excludes:       view.Excludes,
		OwnGroup:       view.OwnGroup,
		BlockSummary:   view.BlockSummary,
		WantSummary:    view.WantSummary,
		ExcludeSummary: view.ExcludeSummary,
		AdsDialog:      adsDialog(draft),
		MenuBase:       menu,
		Section:        accountSection(r.URL.Path),
		UploadAction:   play.UploadAction,
		LandW:          landW,
		LandH:          landH,
		PortW:          portW,
		PortH:          portH,
		LoopAction:     play.LoopAction,
		GroupName:      play.GroupName,
		Media:          play.Media,
		Loop:           play.Loop,
		Schedule:       play.Schedule,
	})
}

func adsDialog(draft *adsDraft) string {
	if draft == nil {
		return ""
	}
	switch draft.Part {
	case "groups", "want", "exclude":
		return draft.Part
	default:
		return ""
	}
}

func (s *Server) deviceRows(r *http.Request, accountID string) ([]deviceRow, error) {
	devs, err := s.store.Devices(r.Context(), accountID)
	if err != nil {
		return nil, err
	}
	groups, err := s.store.Groups(r.Context(), accountID)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(groups))
	for _, g := range groups {
		names[g.ID] = g.Name
	}
	out := make([]deviceRow, 0, len(devs))
	for _, dev := range devs {
		out = append(out, deviceRow{
			ID:          dev.ID,
			Group:       names[dev.GroupID],
			Orientation: orientationLabel(dev),
			Size:        screenLabel(dev),
			Version:     softwareLabel(dev),
			Seen:        s.seenLabel(dev.LastSeen),
		})
	}
	return out, nil
}

func (s *Server) seenLabel(t time.Time) string {
	age := s.now().Sub(t)
	if age >= 0 && age < 2*time.Minute {
		return "gerade erreichbar"
	}
	return "zuletzt " + t.In(schedule.Berlin()).Format("02.01.2006 15:04")
}

func softwareLabel(dev store.Device) string {
	if dev.SoftwareVersion == "" {
		return "—"
	}
	label := dev.SoftwareVersion
	if when := builtLabel(dev.SoftwareBuilt); when != "" {
		label += " vom " + when
	}
	switch dev.Board {
	case "pi4":
		return label + " · Pi 4"
	case "pi5":
		return label + " · Pi 5"
	default:
		return label
	}
}

func builtLabel(raw string) string {
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return ""
	}
	return t.Format("02.01.2006 15:04")
}

func screenLabel(dev store.Device) string {
	if dev.ScreenWidth <= 0 || dev.ScreenHeight <= 0 {
		return "—"
	}
	return strconv.Itoa(dev.ScreenWidth) + "×" + strconv.Itoa(dev.ScreenHeight)
}

func orientationLabel(dev store.Device) string {
	orient, edge, _, err := display.Normalize(dev.Orientation, dev.BottomEdge)
	if err != nil || orient == display.Landscape {
		return "quer"
	}
	if edge == display.EdgeLeft {
		return "hochkant, linke Kante unten"
	}
	return "hochkant, rechte Kante unten"
}

func (s *Server) acceptForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil || !csrfOK(r) {
		s.render(w, r, http.StatusBadRequest, page{Kind: "message", Title: "Eingabe", Error: "Ungültige Eingabe"})
		return false
	}
	return true
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, p page) {
	p.CSRF = s.ensureCSRF(w, r)
	p.Schedule.stamp(p.CSRF)
	if acc, err := s.currentAccount(r); err == nil {
		p.Who = acc.Name
		p.IsAdmin = acc.Role == store.RoleAdmin
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := pageTmpl.ExecuteTemplate(w, "document", p); err != nil {
		slog.Error("template", "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request", "err", err)
	s.render(w, r, http.StatusInternalServerError, page{Kind: "message", Title: "Fehler", Error: "Interner Fehler"})
}

func (s *Server) ensureCSRF(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookie); err == nil && validToken(c.Value) {
		return c.Value
	}
	token, err := newToken()
	if err != nil {
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(domain.SessionLifetime.Seconds()),
	})
	return token
}

func csrfOK(r *http.Request) bool {
	c, err := r.Cookie(csrfCookie)
	if err != nil || !validToken(c.Value) {
		return false
	}
	got := r.FormValue("csrf")
	if len(got) != len(c.Value) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) == 1
}

func validToken(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func withQuery(path, raw string) string {
	if raw == "" {
		return path
	}
	return path + "?" + raw
}

func accountSection(path string) string {
	switch {
	case strings.HasSuffix(path, "/bilder"), strings.HasSuffix(path, "/medien"):
		return "bilder"
	case strings.HasSuffix(path, "/schleife"):
		return "schleife"
	case strings.HasSuffix(path, "/werbung"):
		return "werbung"
	default:
		return "geraete"
	}
}

func hint(r *http.Request) string {
	switch r.URL.Query().Get("hinweis") {
	case "konto":
		return "Kundenkonto ist angelegt. Den Code vom Display hier eintragen."
	case "gekoppelt":
		return "Gerät ist gekoppelt."
	case "werbung":
		return "Gewerbe und Werbung sind gespeichert."
	case "bild":
		return "Bild ist hochgeladen."
	case "bilder":
		return "Bilder sind hochgeladen."
	case "teil":
		return "Nicht jede Datei ließ sich wandeln."
	case "schleife":
		return "Schleife ist gespeichert."
	default:
		return ""
	}
}
