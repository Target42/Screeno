package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"screeno/server/internal/mail"
	"screeno/server/internal/store"
)

const confirmLifetime = 48 * time.Hour

type storeMailer struct {
	store *store.Store
}

func (m storeMailer) Ready() bool {
	cfg, err := m.store.MailSettings(context.Background())
	return err == nil && cfg.Ready()
}

func (m storeMailer) Send(to, subject, body string) error {
	cfg, err := m.store.MailSettings(context.Background())
	if err != nil {
		return err
	}
	return mail.Send(cfg, to, subject, body)
}

func (s *Server) mail() Mailer {
	if s.mailer != nil {
		return s.mailer
	}
	return storeMailer{store: s.store}
}

func (s *Server) saveMail(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	if _, ok := s.adminOnly(w, r); !ok {
		return
	}
	cfg, msg := readMailForm(r)
	if msg != "" {
		s.showMailPage(w, r, msg, http.StatusBadRequest)
		return
	}
	if err := s.store.SaveMailSettings(r.Context(), cfg); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/mail?hinweis=mail", http.StatusSeeOther)
}

func (s *Server) showMail(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.adminOnly(w, r); !ok {
		return
	}
	s.showMailPage(w, r, "", http.StatusOK)
}

func (s *Server) showMailPage(w http.ResponseWriter, r *http.Request, errText string, status int) {
	cfg, err := s.store.MailSettings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	port := ""
	if cfg.Port > 0 {
		port = strconv.Itoa(cfg.Port)
	}
	s.render(w, r, status, page{
		Kind: "mail", Title: "Mailserver", Notice: hint(r), Error: errText,
		AdminNav: "mail",
		MailHost: cfg.Host, MailPort: port, MailUsername: cfg.Username, MailSender: cfg.Sender,
		MailTLS: cfg.TLSMode, MailPasswordOn: cfg.Password != "",
	})
}

func readMailForm(r *http.Request) (store.MailSettings, string) {
	port, err := strconv.Atoi(strings.TrimSpace(r.FormValue("port")))
	if err != nil || port < 1 || port > 65535 {
		return store.MailSettings{}, "Port ist ungültig"
	}
	mode := strings.TrimSpace(r.FormValue("tls_mode"))
	switch mode {
	case "starttls", "tls", "none":
	default:
		return store.MailSettings{}, "Verschlüsselung ist ungültig"
	}
	cfg := store.MailSettings{
		Host:     strings.TrimSpace(r.FormValue("host")),
		Port:     port,
		Username: strings.TrimSpace(r.FormValue("username")),
		Password: r.FormValue("password"),
		Sender:   normEmail(r.FormValue("sender")),
		TLSMode:  mode,
	}
	if cfg.Host == "" || utf8.RuneCountInString(cfg.Host) > 200 {
		return store.MailSettings{}, "Host fehlt oder ist zu lang"
	}
	if !validEmail(cfg.Sender) {
		return store.MailSettings{}, "Absender ist ungültig"
	}
	if utf8.RuneCountInString(cfg.Username) > 200 {
		return store.MailSettings{}, "Benutzername ist zu lang"
	}
	return cfg, ""
}

func (s *Server) confirmEmail(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		s.render(w, r, http.StatusBadRequest, page{Kind: "login", Title: "Anmelden", Error: "Bestätigungslink fehlt"})
		return
	}
	if _, err := s.store.ConsumeConfirmation(r.Context(), token, s.now()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.render(w, r, http.StatusBadRequest, page{Kind: "login", Title: "Anmelden", Error: "Bestätigungslink ist ungültig oder abgelaufen"})
			return
		}
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/anmelden?hinweis=bestaetigt", http.StatusSeeOther)
}

func (s *Server) confirmEmailAPI(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	acc, err := s.store.ConsumeConfirmation(r.Context(), strings.TrimSpace(body.Token), s.now())
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusBadRequest, "Bestätigungslink ist ungültig oder abgelaufen")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accountJSON(acc))
}

func (s *Server) resendConfirm(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	email := normEmail(r.FormValue("email"))
	if !validEmail(email) {
		s.showLogin(w, r, "E-Mail ist ungültig", "", "", email, http.StatusBadRequest)
		return
	}
	acc, _, err := s.store.AccountByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	if err == nil && acc.Role == store.RoleCustomer && !acc.EmailConfirmed {
		if sendErr := s.sendConfirm(r, acc); sendErr != nil {
			s.showLogin(w, r, "Bestätigungsmail ließ sich nicht senden", "", "", email, http.StatusBadGateway)
			return
		}
	}
	s.render(w, r, http.StatusOK, page{
		Kind: "login", Title: "Anmelden", Notice: "Wenn das Konto noch unbestätigt ist, ist eine neue Mail unterwegs.",
		FormEmail: email,
	})
}

func (s *Server) resendConfirmAPI(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	email := normEmail(body.Email)
	if !validEmail(email) {
		writeErr(w, http.StatusBadRequest, "E-Mail ist ungültig")
		return
	}
	acc, _, err := s.store.AccountByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		internal(w, err)
		return
	}
	if err == nil && acc.Role == store.RoleCustomer && !acc.EmailConfirmed {
		if sendErr := s.sendConfirm(r, acc); sendErr != nil {
			writeErr(w, http.StatusBadGateway, "Bestätigungsmail ließ sich nicht senden")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) sendConfirm(r *http.Request, acc store.Account) error {
	if !s.mail().Ready() {
		return mail.ErrNotReady
	}
	token, err := newConfirmToken()
	if err != nil {
		return err
	}
	if err := s.store.SaveConfirmation(r.Context(), acc.ID, token, s.now().Add(confirmLifetime)); err != nil {
		return err
	}
	link := s.confirmLink(r, token)
	body := fmt.Sprintf("Guten Tag,\n\nbitte bestätigen Sie das Screeno-Konto für %s:\n\n%s\n\nDer Link gilt 48 Stunden. Wenn Sie kein Konto angelegt haben, ignorieren Sie diese Mail.\n", acc.Email, link)
	return s.mail().Send(acc.Email, "Screeno: E-Mail bestätigen", body)
}

func (s *Server) confirmLink(r *http.Request, token string) string {
	base := s.publicURL
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + "/bestaetigen?token=" + token
}

func newConfirmToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
