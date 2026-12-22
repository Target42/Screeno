package api

import (
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"screeno/server/internal/display"
	"screeno/server/internal/domain"
	"screeno/server/internal/mail"
	"screeno/server/internal/schedule"
	"screeno/server/internal/store"
)

//go:embed templates/pages.html templates/logo.svg static/leaflet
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

func serveLeaflet(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	b, err := templateFS.ReadFile("static/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".png"):
		w.Header().Set("Content-Type", "image/png")
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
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
	FormTitle      string
	FormEmail      string
	MailHost       string
	MailPort       string
	MailUsername   string
	MailSender     string
	MailTLS        string
	MailPasswordOn bool
	AdminNav       string
	Query          string
	QueryEscaped   string
	Page           int
	Pages          int
	PrevPage       int
	NextPage       int
	Total          int
	TitleAction    string
	PlaceAction    string
	AccountPlace   bool
	AccountAddress string
	AccountLat     string
	AccountLon     string
	AccountZone    string
	AccountMapLat  string
	AccountMapLon  string
	AccountMapZoom string
	Pins           []mapPin
	Code           string
	Action         string
	DeviceAction   string
	MarginAction   string
	DeleteAction   string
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
	PlaceDialog    string
	MenuBase       string
	Section        string
	UploadAction   string
	LandW          int
	LandH          int
	PortW          int
	PortH          int
	LoopAction     string
	PlanAction     string
	GroupName      string
	Media          []mediaCard
	Loop           []loopCard
	Playlists      []playlistCard
	Schedule       scheduleView
}

type customerRow struct {
	ID        string
	Name      string
	Title     string
	Email     string
	Confirmed bool
}

type deviceRow struct {
	ID           string
	Name         string
	Group        string
	Orientation  string
	Size         string
	Version      string
	Seen         string
	Storage      string
	UpdateTo     string
	UpdateReady  bool
	Names        []nameChoice
	MarginMode   string
	MarginText   string
	MarginURL    string
	MarginColor  string
	MarginTextOn bool
	MarginQROn   bool
	Lage         string
	LogUpload    bool
	LogWhen      string
	LogReason    string
	LogText      string
	PlaceSet     bool
	Address      string
	Latitude     string
	Longitude    string
	Timezone     string
	MapLat       string
	MapLon       string
	MapZoom      string
}

type nameChoice struct {
	ID   string
	Name string
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if acc, err := s.currentAccount(r); err == nil {
		if acc.Role == store.RoleAdmin {
			s.showCustomers(w, r, "", "", "", "", http.StatusOK)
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
	s.showLanding(w, r)
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if !s.guestAuthPage(w, r) {
		return
	}
	s.render(w, r, http.StatusOK, page{Kind: "login", Title: "Anmelden", Notice: hint(r)})
}

func (s *Server) registerPage(w http.ResponseWriter, r *http.Request) {
	if !s.guestAuthPage(w, r) {
		return
	}
	s.render(w, r, http.StatusOK, page{Kind: "register", Title: "Konto anlegen", Notice: hint(r)})
}

func (s *Server) guestAuthPage(w http.ResponseWriter, r *http.Request) bool {
	if acc, err := s.currentAccount(r); err == nil {
		if acc.Role == store.RoleAdmin {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return false
		}
		http.Redirect(w, r, "/geraete", http.StatusSeeOther)
		return false
	}
	n, err := s.store.AdminCount(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	if n == 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return false
	}
	return true
}

func (s *Server) showLanding(w http.ResponseWriter, r *http.Request) {
	pins, err := s.companyPins(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, page{Kind: "home", Title: "Screeno", Notice: hint(r), Pins: pins})
}

func (s *Server) signUp(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	if _, err := s.currentAccount(r); err == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	n, err := s.store.AdminCount(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if n == 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	email := normEmail(r.FormValue("email"))
	name := strings.TrimSpace(r.FormValue("name"))
	title := strings.TrimSpace(r.FormValue("title"))
	password := r.FormValue("password")
	if msg := accountProblems(email, password, name); msg != "" {
		s.showRegister(w, r, msg, name, title, email, http.StatusBadRequest)
		return
	}
	if title == "" {
		title = name
	} else if cleaned, msg := cleanTitle(title); msg != "" {
		s.showRegister(w, r, msg, name, title, email, http.StatusBadRequest)
		return
	} else {
		title = cleaned
	}
	if !s.mail().Ready() {
		s.showRegister(w, r, "Mailversand ist nicht eingerichtet", name, title, email, http.StatusServiceUnavailable)
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	acc, err := s.store.CreateAccount(r.Context(), email, hash, name, s.now())
	if errors.Is(err, store.ErrEmailTaken) {
		s.showRegister(w, r, "E-Mail ist bereits registriert", name, title, email, http.StatusConflict)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if title != acc.Title {
		if err := s.store.SetAccountTitle(r.Context(), acc.ID, title); err != nil {
			s.fail(w, r, err)
			return
		}
		acc.Title = title
	}
	if err := s.sendConfirm(r, acc); err != nil {
		msg := "Bestätigungsmail ließ sich nicht senden"
		if errors.Is(err, mail.ErrNotReady) {
			msg = "Mailversand ist nicht eingerichtet"
		}
		s.showRegister(w, r, msg, name, title, email, http.StatusBadGateway)
		return
	}
	s.render(w, r, http.StatusOK, page{
		Kind: "login", Title: "Anmelden",
		Notice:    "Bitte die E-Mail bestätigen. Wir haben einen Link an " + email + " geschickt.",
		FormEmail: email,
	})
}

func (s *Server) showLogin(w http.ResponseWriter, r *http.Request, errText, name, title, email string, status int) {
	s.render(w, r, status, page{
		Kind: "login", Title: "Anmelden", Error: errText,
		FormName: name, FormTitle: title, FormEmail: email,
	})
}

func (s *Server) showRegister(w http.ResponseWriter, r *http.Request, errText, name, title, email string, status int) {
	s.render(w, r, status, page{
		Kind: "register", Title: "Konto anlegen", Error: errText,
		FormName: name, FormTitle: title, FormEmail: email,
	})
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
	if !acc.EmailConfirmed {
		s.render(w, r, http.StatusForbidden, page{
			Kind: "login", Title: "Anmelden",
			Error: "Bitte zuerst die E-Mail bestätigen", FormEmail: email,
		})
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

func (s *Server) deleteOwnAccount(w http.ResponseWriter, r *http.Request) {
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
			Kind: "message", Title: "Berechtigung", Error: "Ein Kundenkonto löscht sich selbst",
		})
		return
	}
	if r.FormValue("confirm") != "ja" {
		s.showDevices(w, r, acc, "", "Bitte das Löschen bestätigen.", "", http.StatusBadRequest, nil)
		return
	}
	if err := s.deleteCustomer(r, acc.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	clearCookie(w, sessionCookie)
	clearCookie(w, csrfCookie)
	http.Redirect(w, r, "/anmelden?hinweis=konto-weg", http.StatusSeeOther)
}

func (s *Server) deleteCustomerAccount(w http.ResponseWriter, r *http.Request) {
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
	if r.FormValue("confirm") != "ja" {
		s.showDevices(w, r, owner, "", "Bitte das Löschen bestätigen.", "", http.StatusBadRequest, nil)
		return
	}
	if err := s.deleteCustomer(r, owner.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.missingCustomer(w, r)
			return
		}
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/?hinweis=konto-weg", http.StatusSeeOther)
}

func (s *Server) deleteCustomer(r *http.Request, accountID string) error {
	if err := s.store.DeleteCustomer(r.Context(), accountID); err != nil {
		return err
	}
	if err := s.removeCustomerMedia(accountID); err != nil {
		slog.Error("kundenordner", "konto", accountID, "err", err)
	}
	return nil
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
	title := strings.TrimSpace(r.FormValue("title"))
	password := r.FormValue("password")
	if msg := accountProblems(email, password, name); msg != "" {
		s.showCustomers(w, r, msg, name, title, email, http.StatusBadRequest)
		return
	}
	if title == "" {
		title = name
	} else if cleaned, msg := cleanTitle(title); msg != "" {
		s.showCustomers(w, r, msg, name, title, email, http.StatusBadRequest)
		return
	} else {
		title = cleaned
	}
	hash, err := hashPassword(password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	acc, err := s.store.CreateAccount(r.Context(), email, hash, name, s.now())
	if errors.Is(err, store.ErrEmailTaken) {
		s.showCustomers(w, r, "E-Mail ist bereits registriert", name, title, email, http.StatusConflict)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if title != acc.Title {
		if err := s.store.SetAccountTitle(r.Context(), acc.ID, title); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := s.store.ConfirmAccount(r.Context(), acc.ID); err != nil {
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

func (s *Server) saveOwnDevice(w http.ResponseWriter, r *http.Request) {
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
			Kind: "message", Title: "Berechtigung", Error: "Geräte gehören zu einem Kundenkonto",
		})
		return
	}
	s.saveDevice(w, r, acc, deviceFormBase(r, acc, false))
}

func (s *Server) saveCustomerDevice(w http.ResponseWriter, r *http.Request) {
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
	s.saveDevice(w, r, owner, deviceFormBase(r, owner, true))
}

func deviceFormBase(r *http.Request, owner store.Account, admin bool) string {
	section := accountSection(r.URL.Path)
	if admin {
		return "/kunden/" + owner.ID + "/" + section
	}
	return "/" + section
}

func (s *Server) saveDevice(w http.ResponseWriter, r *http.Request, owner store.Account, base string) {
	deviceID, ok := canonicalUUID(r.FormValue("device_id"))
	if !ok {
		s.showDevices(w, r, owner, "", "Gerät nicht gefunden", "", http.StatusNotFound, nil)
		return
	}
	var err error
	var hintKey string
	switch r.FormValue("op") {
	case "name":
		name, msg := cleanDeviceName(r.FormValue("name"))
		if msg != "" {
			s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
			return
		}
		err = s.store.SetDeviceName(r.Context(), owner.ID, deviceID, name)
		hintKey = "name"
	case "delete":
		err = s.store.DeleteDevice(r.Context(), owner.ID, deviceID)
		hintKey = "geloescht"
	case "adopt":
		fromID, fromOK := canonicalUUID(r.FormValue("from_id"))
		if !fromOK || fromID == deviceID {
			s.showDevices(w, r, owner, "", "Ungültige Eingabe", "", http.StatusBadRequest, nil)
			return
		}
		_, err = s.store.AdoptDevice(r.Context(), owner.ID, deviceID, fromID)
		hintKey = "uebernommen"
	case "update":
		status, msg, err := s.releaseUpdate(r, owner.ID, deviceID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if status != 0 {
			s.showDevices(w, r, owner, "", msg, "", status, nil)
			return
		}
		hintKey = "update"
	case "margin":
		mode, text, rawURL, color, msg := cleanMargin(r.FormValue("mode"), r.FormValue("text"), r.FormValue("url"), r.FormValue("color"))
		if msg != "" {
			s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
			return
		}
		err = s.store.SetDeviceMargin(r.Context(), owner.ID, deviceID, mode, text, rawURL, color)
		hintKey = "rand"
	case "orientation":
		orient, edge, msg := parseLage(r.FormValue("lage"))
		if msg != "" {
			s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
			return
		}
		err = s.store.SetDeviceOrientation(r.Context(), owner.ID, deviceID, orient, edge)
		hintKey = "ausrichtung"
	case "logs":
		err = s.store.SetDeviceLogUpload(r.Context(), owner.ID, deviceID, r.FormValue("log_upload") == "ja")
		hintKey = "logs"
	case "location":
		p, msg := parsePlaceForm(r.FormValue("address"), r.FormValue("latitude"), r.FormValue("longitude"), r.FormValue("timezone"))
		if msg != "" {
			s.showDevicePage(w, r, owner, "", msg, "", http.StatusBadRequest, nil, deviceID)
			return
		}
		err = s.store.SetDevicePlace(r.Context(), owner.ID, deviceID, p)
		hintKey = "standort"
	default:
		s.showDevices(w, r, owner, "", "Ungültige Eingabe", "", http.StatusBadRequest, nil)
		return
	}
	if err != nil {
		status, msg, known := deviceFailure(err)
		if !known {
			s.fail(w, r, err)
			return
		}
		if hintKey == "standort" {
			s.showDevicePage(w, r, owner, "", msg, "", status, nil, deviceID)
			return
		}
		s.showDevices(w, r, owner, "", msg, "", status, nil)
		return
	}
	http.Redirect(w, r, base+"?hinweis="+hintKey, http.StatusSeeOther)
}

func deviceFailure(err error) (int, string, bool) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "Gerät nicht gefunden", true
	case errors.Is(err, store.ErrNameTaken):
		return http.StatusConflict, "Diesen Namen trägt schon ein Gerät. Den neuen Pi kannst du diesem Namen zuordnen.", true
	case errors.Is(err, store.ErrUnnamed):
		return http.StatusBadRequest, "Dieses Gerät hat noch keinen Namen", true
	default:
		return 0, "", false
	}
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
		http.Redirect(w, r, "/anmelden", http.StatusSeeOther)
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

const customerPageSize = 20

func (s *Server) showCustomers(w http.ResponseWriter, r *http.Request, errText, name, title, email string, status int) {
	query, pageNo := customerListQuery(r)
	list, total, err := s.store.SearchCustomers(r.Context(), query, (pageNo-1)*customerPageSize, customerPageSize)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pages := (total + customerPageSize - 1) / customerPageSize
	if pages == 0 {
		pages = 1
	}
	if pageNo > pages {
		pageNo = pages
		list, total, err = s.store.SearchCustomers(r.Context(), query, (pageNo-1)*customerPageSize, customerPageSize)
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	rows := make([]customerRow, 0, len(list))
	for _, acc := range list {
		rows = append(rows, customerRow{
			ID: acc.ID, Name: acc.Name, Title: accountTitle(acc), Email: acc.Email, Confirmed: acc.EmailConfirmed,
		})
	}
	prev, next := 0, 0
	if pageNo > 1 {
		prev = pageNo - 1
	}
	if pageNo < pages {
		next = pageNo + 1
	}
	s.render(w, r, status, page{
		Kind: "customers", Title: "Kunden", Notice: hint(r), Error: errText,
		FormName: name, FormTitle: title, FormEmail: email, Customers: rows,
		AdminNav: "kunden", Query: query, QueryEscaped: url.QueryEscape(query), Page: pageNo, Pages: pages,
		PrevPage: prev, NextPage: next, Total: total,
	})
}

func customerListQuery(r *http.Request) (string, int) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 120 {
		q = string([]rune(q)[:120])
	}
	pageNo := 1
	if n, err := strconv.Atoi(r.URL.Query().Get("seite")); err == nil && n > 0 {
		pageNo = n
	}
	return q, pageNo
}

func (s *Server) showDevices(w http.ResponseWriter, r *http.Request, owner store.Account, notice, errText, code string, status int, draft *adsDraft) {
	s.showDevicePage(w, r, owner, notice, errText, code, status, draft, "")
}

func (s *Server) showDevicePage(w http.ResponseWriter, r *http.Request, owner store.Account, notice, errText, code string, status int, draft *adsDraft, placeDialog string) {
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
	deviceAction := "/geraete"
	marginAction := "/rand"
	deleteAction := "/loeschen"
	adsAction := "/werbung"
	titleAction := "/titel"
	placeAction := "/standort"
	menu := ""
	if viewer, err := s.currentAccount(r); err == nil && viewer.Role == store.RoleAdmin {
		action = "/kunden/" + owner.ID + "/koppeln"
		deviceAction = "/kunden/" + owner.ID + "/geraete"
		marginAction = "/kunden/" + owner.ID + "/rand"
		deleteAction = "/kunden/" + owner.ID + "/loeschen"
		adsAction = "/kunden/" + owner.ID + "/werbung"
		titleAction = "/kunden/" + owner.ID + "/titel"
		placeAction = "/kunden/" + owner.ID + "/standort"
		menu = "/kunden/" + owner.ID
	}
	accountPlace := accountPlaceView(owner.Place)
	s.render(w, r, status, page{
		Kind: "devices", Title: accountTitle(owner), Notice: notice, Error: errText, Code: code, Action: action,
		DeviceAction:   deviceAction,
		MarginAction:   marginAction,
		DeleteAction:   deleteAction,
		TitleAction:    titleAction,
		PlaceAction:    placeAction,
		AccountPlace:   accountPlace.Set,
		AccountAddress: accountPlace.Address,
		AccountLat:     accountPlace.Latitude,
		AccountLon:     accountPlace.Longitude,
		AccountZone:    accountPlace.Timezone,
		AccountMapLat:  accountPlace.MapLat,
		AccountMapLon:  accountPlace.MapLon,
		AccountMapZoom: accountPlace.MapZoom,
		Focus:          customerRow{ID: owner.ID, Name: owner.Name, Title: accountTitle(owner), Email: owner.Email},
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
		PlaceDialog:    placeDialog,
		MenuBase:       menu,
		Section:        accountSection(r.URL.Path),
		UploadAction:   play.UploadAction,
		LandW:          landW,
		LandH:          landH,
		PortW:          portW,
		PortH:          portH,
		LoopAction:     play.LoopAction,
		PlanAction:     play.PlanAction,
		GroupName:      play.GroupName,
		Media:          play.Media,
		Loop:           play.Loop,
		Playlists:      play.Playlists,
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
	groupNames := make(map[string]string, len(groups))
	for _, g := range groups {
		groupNames[g.ID] = g.Name
	}
	var named []nameChoice
	for _, dev := range devs {
		if dev.Name != "" {
			named = append(named, nameChoice{ID: dev.ID, Name: dev.Name})
		}
	}
	acc, err := s.store.Account(r.Context(), accountID)
	if err != nil {
		return nil, err
	}
	out := make([]deviceRow, 0, len(devs))
	for _, dev := range devs {
		var choices []nameChoice
		for _, choice := range named {
			if choice.ID != dev.ID {
				choices = append(choices, choice)
			}
		}
		target, ready := s.pendingUpdate(dev)
		row := deviceRow{
			ID:           dev.ID,
			Name:         dev.Name,
			Group:        groupNames[dev.GroupID],
			Orientation:  orientationLabel(dev),
			Size:         screenLabel(dev),
			Version:      softwareLabel(dev),
			Seen:         s.seenLabel(dev.LastSeen),
			Storage:      storageLabel(dev),
			UpdateTo:     target,
			UpdateReady:  ready,
			Names:        choices,
			MarginMode:   dev.MarginMode,
			MarginText:   dev.MarginText,
			MarginURL:    dev.MarginURL,
			MarginColor:  marginColor(dev.MarginColor),
			MarginTextOn: dev.MarginMode == "text",
			MarginQROn:   dev.MarginMode == "qr",
			Lage:         lageOf(dev),
			LogUpload:    dev.LogUpload,
		}
		if latest, err := s.store.LatestDeviceLog(r.Context(), dev.ID); err == nil {
			row.LogWhen = latest.CreatedAt.In(schedule.Berlin()).Format("02.01.2006 15:04")
			row.LogReason = latest.Reason
			row.LogText = latest.Body
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		fillPlace(&row, dev, suggestionFor(acc.Place, groups, dev.GroupID))
		out = append(out, row)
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

func storageLabel(dev store.Device) string {
	var parts []string
	if dev.DiskFree != nil && dev.DiskTotal != nil && *dev.DiskTotal > 0 {
		parts = append(parts, byteLabel(*dev.DiskFree)+" von "+byteLabel(*dev.DiskTotal)+" frei")
	} else if dev.DiskFree != nil {
		parts = append(parts, byteLabel(*dev.DiskFree)+" frei")
	}
	if dev.ImageCount != nil {
		parts = append(parts, countLabel(*dev.ImageCount, "Bild", "Bilder"))
	}
	if dev.VideoCount != nil {
		parts = append(parts, countLabel(*dev.VideoCount, "Video", "Videos"))
	}
	return strings.Join(parts, " · ")
}

func byteLabel(n int64) string {
	if n < 0 {
		n = 0
	}
	const mb = 1024 * 1024
	const gb = 1024 * mb
	if n < gb {
		return strconv.FormatInt((n+mb/2)/mb, 10) + " MB"
	}
	tenths := (n*10 + gb/2) / gb
	return strconv.FormatInt(tenths/10, 10) + "," + strconv.FormatInt(tenths%10, 10) + " GB"
}

func countLabel(n int64, one, many string) string {
	word := many
	if n == 1 {
		word = one
	}
	return strconv.FormatInt(n, 10) + " " + word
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
		if err == nil && edge == display.EdgeTop {
			return "quer, überkopf"
		}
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
	for i := range p.Playlists {
		p.Playlists[i].Editor.CSRF = p.CSRF
	}
	if acc, err := s.currentAccount(r); err == nil {
		p.Who = acc.Name
		p.IsAdmin = acc.Role == store.RoleAdmin
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' https://tile.openstreetmap.org; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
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
	case strings.HasSuffix(path, "/spielplan"):
		return "spielplan"
	case strings.HasSuffix(path, "/werbung"):
		return "werbung"
	case strings.HasSuffix(path, "/rand"):
		return "rand"
	default:
		return "geraete"
	}
}

func hint(r *http.Request) string {
	switch r.URL.Query().Get("hinweis") {
	case "konto":
		return "Kundenkonto ist angelegt. Den Code vom Display hier eintragen."
	case "registriert":
		return "Konto ist angelegt."
	case "bestaetigt":
		return "E-Mail ist bestätigt. Jetzt anmelden."
	case "mail":
		return "Mailserver ist gespeichert."
	case "konto-weg":
		return "Kundenkonto ist gelöscht."
	case "gekoppelt":
		return "Gerät ist gekoppelt."
	case "name":
		return "Name ist gespeichert."
	case "titel":
		return "Titel ist gespeichert."
	case "adresse":
		return "Adresse ist gespeichert."
	case "rand":
		return "Rand ist gespeichert."
	case "ausrichtung":
		return "Ausrichtung ist gespeichert."
	case "logs":
		return "Log-Upload ist gespeichert."
	case "standort":
		return "Standort ist gespeichert."
	case "geloescht":
		return "Gerät ist entfernt."
	case "uebernommen":
		return "Der Pi trägt jetzt den bisherigen Namen. Der alte Pi ist entfernt."
	case "update":
		return "Das Gerät holt den Stand beim nächsten Kontakt."
	case "werbung":
		return "Gewerbe und Werbung sind gespeichert."
	case "bild":
		return "Bild ist hochgeladen."
	case "bilder":
		return "Bilder sind hochgeladen."
	case "video":
		return "Video ist hochgeladen."
	case "videos":
		return "Videos sind hochgeladen."
	case "teil":
		return "Nicht jede Datei ließ sich wandeln."
	case "schleife":
		return "Schleife ist gespeichert."
	case "spielplan":
		return "Spielplan ist gespeichert."
	default:
		return ""
	}
}
