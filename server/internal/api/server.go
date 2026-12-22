// Package api ist die HTTP-Schnittstelle des Screeno-Servers.
//
// Kunden und die Plattform melden sich mit dem Cookie screeno_session an.
// Die Seiten im Browser liegen unter /. Ein Gerät weist sich
// mit den Headern X-Device-Id (UUID) und X-Device-Secret (Base32) aus.
// X-Screeno-Version, X-Screeno-Board und X-Screeno-Built melden den laufenden Stand.
// X-Screeno-Free und X-Screeno-Total melden freien und gesamten Platz der Datenpartition.
// X-Screeno-Images und X-Screeno-Videos zählen die Dateien auf der Karte.
// Die Version ist die Release-Nummer, der Zeitpunkt sagt, welcher Bau neuer ist.
//
//	POST   /v1/accounts
//	POST   /v1/confirmations
//	POST   /v1/confirmations/resend
//	POST   /v1/sessions
//	DELETE /v1/sessions
//	GET    /v1/me
//	DELETE /v1/me
//	PUT    /v1/location
//	DELETE /v1/location
//	GET    /v1/groups
//	POST   /v1/groups
//	GET    /v1/groups/{id}/loop
//	PUT    /v1/groups/{id}/loop
//	PUT    /v1/groups/{id}/location
//	DELETE /v1/groups/{id}/location
//	GET    /v1/groups/{id}/schedule
//	PUT    /v1/groups/{id}/days/{weekday}
//	POST   /v1/groups/{id}/days/{weekday}/windows
//	PUT    /v1/groups/{id}/windows/{windowID}
//	DELETE /v1/groups/{id}/windows/{windowID}
//	POST   /v1/groups/{id}/periods
//	PUT    /v1/groups/{id}/periods/{periodID}
//	DELETE /v1/groups/{id}/periods/{periodID}
//	PUT    /v1/groups/{id}/periods/{periodID}/days/{weekday}
//	POST   /v1/groups/{id}/periods/{periodID}/days/{weekday}/windows
//	POST   /v1/media
//	GET    /v1/media
//	GET    /v1/media/{id}/landscape
//	GET    /v1/media/{id}/portrait
//	GET    /v1/devices
//	PUT    /v1/devices/{id}/name
//	DELETE /v1/devices/{id}
//	POST   /v1/devices/{id}/adopt
//	PUT    /v1/devices/{id}/group
//	PUT    /v1/devices/{id}/orientation
//	PUT    /v1/devices/{id}/margin
//	PUT    /v1/devices/{id}/logs
//	PUT    /v1/devices/{id}/location
//	DELETE /v1/devices/{id}/location
//	POST   /v1/pairings
//	POST   /v1/devices/hello
//	GET    /v1/sync
//	POST   /v1/logs
//	GET    /v1/updates/{version}/{board}
//	GET    /v1/updates/{version}/{board}/signature
//	GET    /healthz
package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"screeno/server/internal/domain"
	"screeno/server/internal/store"
)

const sessionCookie = "screeno_session"

var errUnauth = errors.New("api: unauth")

// Mailer verschickt die Bestätigungsmail. Tests setzen einen Mitschnitt.
type Mailer interface {
	Ready() bool
	Send(to, subject, body string) error
}

// Server bedient die HTTP-Schnittstelle.
type Server struct {
	store     *store.Store
	dataDir   string
	now       func() time.Time
	mailer    Mailer
	publicURL string
}

// New baut den Server. Die Uhr ist die Systemzeit.
func New(st *store.Store, dataDir string) *Server {
	return &Server{store: st, dataDir: dataDir, now: time.Now}
}

// SetClock setzt die Uhr. Tests nutzen das, der Betrieb lässt sie auf time.Now.
func (s *Server) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// SetMailer setzt den Mailversand. Ohne eigenen Mailer gilt der gespeicherte Mailserver.
func (s *Server) SetMailer(m Mailer) {
	s.mailer = m
}

// SetPublicURL setzt die öffentliche Adresse für Links in Mails.
func (s *Server) SetPublicURL(raw string) {
	s.publicURL = strings.TrimRight(strings.TrimSpace(raw), "/")
}

// Handler ist der komplette HTTP-Handler inklusive Kopfzeilen und Zugriffsprotokoll.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /logo.svg", serveLogo)
	mux.HandleFunc("GET /leaflet/{file}", serveLeaflet)
	mux.HandleFunc("GET /leaflet/images/{file}", serveLeaflet)
	mux.HandleFunc("GET /ort", s.reversePlace)
	mux.HandleFunc("GET /karte", s.publicMap)
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /anmelden", s.loginPage)
	mux.HandleFunc("GET /registrieren", s.registerPage)
	mux.HandleFunc("GET /mail", s.showMail)
	mux.HandleFunc("POST /einrichten", s.setup)
	mux.HandleFunc("POST /anmelden", s.signIn)
	mux.HandleFunc("POST /registrieren", s.signUp)
	mux.HandleFunc("GET /bestaetigen", s.confirmEmail)
	mux.HandleFunc("POST /bestaetigung", s.resendConfirm)
	mux.HandleFunc("POST /mail", s.saveMail)
	mux.HandleFunc("POST /abmelden", s.signOut)
	mux.HandleFunc("POST /kunden", s.createCustomer)
	mux.HandleFunc("POST /titel", s.saveOwnTitle)
	mux.HandleFunc("POST /kunden/{id}/titel", s.saveCustomerTitle)
	mux.HandleFunc("POST /standort", s.saveOwnPlace)
	mux.HandleFunc("POST /kunden/{id}/standort", s.saveCustomerPlace)
	mux.HandleFunc("POST /loeschen", s.deleteOwnAccount)
	mux.HandleFunc("POST /kunden/{id}/loeschen", s.deleteCustomerAccount)
	mux.HandleFunc("GET /kunden/{id}", s.customerPage)
	mux.HandleFunc("GET /geraete", s.ownArea)
	mux.HandleFunc("GET /bilder", s.ownArea)
	mux.HandleFunc("GET /schleife", s.ownArea)
	mux.HandleFunc("GET /spielplan", s.ownArea)
	mux.HandleFunc("GET /werbung", s.ownArea)
	mux.HandleFunc("GET /rand", s.ownArea)
	mux.HandleFunc("GET /kunden/{id}/geraete", s.customerArea)
	mux.HandleFunc("GET /kunden/{id}/bilder", s.customerArea)
	mux.HandleFunc("GET /kunden/{id}/schleife", s.customerArea)
	mux.HandleFunc("GET /kunden/{id}/spielplan", s.customerArea)
	mux.HandleFunc("GET /kunden/{id}/werbung", s.customerArea)
	mux.HandleFunc("GET /kunden/{id}/rand", s.customerArea)
	mux.HandleFunc("POST /kunden/{id}/koppeln", s.pairCustomer)
	mux.HandleFunc("POST /kunden/{id}/werbung", s.saveCustomerAds)
	mux.HandleFunc("POST /geraete", s.saveOwnDevice)
	mux.HandleFunc("POST /rand", s.saveOwnDevice)
	mux.HandleFunc("POST /kunden/{id}/geraete", s.saveCustomerDevice)
	mux.HandleFunc("POST /kunden/{id}/rand", s.saveCustomerDevice)
	mux.HandleFunc("POST /koppeln", s.pairOwn)
	mux.HandleFunc("POST /werbung", s.saveOwnAds)
	mux.HandleFunc("POST /medien", s.uploadOwn)
	mux.HandleFunc("POST /schleife", s.loopOwn)
	mux.HandleFunc("POST /spielplan", s.loopOwn)
	mux.HandleFunc("GET /medien/{id}", s.previewMedia)
	mux.HandleFunc("POST /kunden/{id}/medien", s.uploadCustomer)
	mux.HandleFunc("POST /kunden/{id}/schleife", s.loopCustomer)
	mux.HandleFunc("POST /kunden/{id}/spielplan", s.loopCustomer)
	mux.HandleFunc("POST /v1/accounts", s.register)
	mux.HandleFunc("POST /v1/confirmations", s.confirmEmailAPI)
	mux.HandleFunc("POST /v1/confirmations/resend", s.resendConfirmAPI)
	mux.HandleFunc("POST /v1/sessions", s.login)
	mux.HandleFunc("DELETE /v1/sessions", s.logout)
	mux.HandleFunc("GET /v1/me", s.me)
	mux.HandleFunc("DELETE /v1/me", s.deleteMe)
	mux.HandleFunc("PUT /v1/location", s.putAccountPlace)
	mux.HandleFunc("DELETE /v1/location", s.deleteAccountPlace)
	mux.HandleFunc("GET /v1/groups", s.listGroups)
	mux.HandleFunc("POST /v1/groups", s.createGroup)
	mux.HandleFunc("GET /v1/groups/{id}/loop", s.getLoop)
	mux.HandleFunc("PUT /v1/groups/{id}/loop", s.putLoop)
	mux.HandleFunc("PUT /v1/groups/{id}/location", s.putGroupPlace)
	mux.HandleFunc("DELETE /v1/groups/{id}/location", s.deleteGroupPlace)
	mux.HandleFunc("GET /v1/groups/{id}/schedule", s.getSchedule)
	mux.HandleFunc("PUT /v1/groups/{id}/days/{weekday}", s.putDay)
	mux.HandleFunc("POST /v1/groups/{id}/days/{weekday}/windows", s.createDayWindow)
	mux.HandleFunc("PUT /v1/groups/{id}/windows/{windowID}", s.updateWindow)
	mux.HandleFunc("DELETE /v1/groups/{id}/windows/{windowID}", s.deleteWindow)
	mux.HandleFunc("POST /v1/groups/{id}/periods", s.createPeriod)
	mux.HandleFunc("PUT /v1/groups/{id}/periods/{periodID}", s.updatePeriod)
	mux.HandleFunc("DELETE /v1/groups/{id}/periods/{periodID}", s.deletePeriod)
	mux.HandleFunc("PUT /v1/groups/{id}/periods/{periodID}/days/{weekday}", s.putPeriodDay)
	mux.HandleFunc("POST /v1/groups/{id}/periods/{periodID}/days/{weekday}/windows", s.createPeriodWindow)
	mux.HandleFunc("POST /v1/media", s.upload)
	mux.HandleFunc("GET /v1/media", s.listMedia)
	mux.HandleFunc("GET /v1/media/{id}/landscape", s.mediaFile("landscape"))
	mux.HandleFunc("GET /v1/media/{id}/portrait", s.mediaFile("portrait"))
	mux.HandleFunc("GET /v1/devices", s.listDevices)
	mux.HandleFunc("PUT /v1/devices/{id}/name", s.putDeviceName)
	mux.HandleFunc("DELETE /v1/devices/{id}", s.deleteDevice)
	mux.HandleFunc("POST /v1/devices/{id}/adopt", s.adoptDevice)
	mux.HandleFunc("PUT /v1/devices/{id}/group", s.assignGroup)
	mux.HandleFunc("PUT /v1/devices/{id}/orientation", s.putOrientation)
	mux.HandleFunc("PUT /v1/devices/{id}/margin", s.putMargin)
	mux.HandleFunc("PUT /v1/devices/{id}/logs", s.putLogUpload)
	mux.HandleFunc("PUT /v1/devices/{id}/location", s.putDevicePlace)
	mux.HandleFunc("DELETE /v1/devices/{id}/location", s.deleteDevicePlace)
	mux.HandleFunc("POST /v1/pairings", s.pair)
	mux.HandleFunc("POST /v1/devices/hello", s.hello)
	mux.HandleFunc("GET /v1/sync", s.sync)
	mux.HandleFunc("POST /v1/logs", s.postDeviceLog)
	mux.HandleFunc("GET /v1/updates/{version}/{board}/signature", s.updateSignature)
	mux.HandleFunc("GET /v1/updates/{version}/{board}", s.updatePackage)
	return secureHeaders(logRequests(mux))
}

func (s *Server) currentAccount(r *http.Request) (store.Account, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return store.Account{}, errUnauth
	}
	acc, err := s.store.AccountBySession(r.Context(), c.Value, s.now())
	if err != nil {
		return store.Account{}, errUnauth
	}
	if !acc.EmailConfirmed {
		return store.Account{}, errUnauth
	}
	return acc, nil
}

func (s *Server) requireAccount(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	acc, err := s.currentAccount(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "Anmeldung fehlt")
		return store.Account{}, false
	}
	return acc, true
}

func (s *Server) issueSession(w http.ResponseWriter, r *http.Request, accountID string) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	exp := s.now().Add(domain.SessionLifetime)
	if err := s.store.CreateSession(r.Context(), accountID, token, exp); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  exp,
		MaxAge:   int(domain.SessionLifetime.Seconds()),
	})
	return nil
}

func accountJSON(a store.Account) map[string]any {
	item := map[string]any{
		"id":              a.ID,
		"email":           a.Email,
		"name":            a.Name,
		"title":           accountTitle(a),
		"role":            a.Role,
		"email_confirmed": a.EmailConfirmed,
		"location":        nil,
	}
	if a.Place.Set {
		item["location"] = placeJSON(a.Place)
	}
	return item
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func internal(w http.ResponseWriter, err error) {
	slog.Error("request", "err", err)
	writeErr(w, http.StatusInternalServerError, "Interner Fehler")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, "Ungültige Eingabe")
		return false
	}
	return true
}

func newToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func validID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func jsonTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(ww, r)
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", ww.status, "ms", time.Since(start).Milliseconds())
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
