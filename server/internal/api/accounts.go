package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"screeno/server/internal/store"
)

var dummyPasswordHash []byte

func init() {
	var err error
	dummyPasswordHash, err = bcrypt.GenerateFromPassword([]byte("screeno-dummy-password"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	email := normEmail(body.Email)
	name := strings.TrimSpace(body.Name)
	if msg := accountProblems(email, body.Password, name); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	hash, err := hashPassword(body.Password)
	if err != nil {
		internal(w, err)
		return
	}
	if !s.mail().Ready() {
		writeErr(w, http.StatusServiceUnavailable, "Mailversand ist nicht eingerichtet")
		return
	}
	acc, err := s.store.CreateAccount(r.Context(), email, hash, name, s.now())
	if errors.Is(err, store.ErrEmailTaken) {
		writeErr(w, http.StatusConflict, "E-Mail ist bereits registriert")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	if err := s.sendConfirm(r, acc); err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, accountJSON(acc))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	acc, err := s.checkPassword(r, normEmail(body.Email), body.Password)
	if errors.Is(err, errUnauth) {
		writeErr(w, http.StatusUnauthorized, "E-Mail oder Passwort ist falsch")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	if !acc.EmailConfirmed {
		writeErr(w, http.StatusForbidden, "Bitte zuerst die E-Mail bestätigen")
		return
	}
	if err := s.issueSession(w, r, acc.ID); err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accountJSON(acc))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.store.DeleteSession(r.Context(), c.Value); err != nil {
			internal(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, accountJSON(acc))
}

func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	if acc.Role != store.RoleCustomer {
		writeErr(w, http.StatusForbidden, "Ein Kundenkonto löscht sich selbst")
		return
	}
	if err := s.deleteCustomer(r, acc.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Konto nicht gefunden")
			return
		}
		internal(w, err)
		return
	}
	clearCookie(w, sessionCookie)
	w.WriteHeader(http.StatusNoContent)
}

// BootstrapAdmin legt den Administrator an, wenn die E-Mail noch frei ist.
// Existiert sie schon als Administrator, bleibt das Passwort unverändert.
// created ist wahr, wenn dieses Konto gerade neu angelegt wurde.
func (s *Server) BootstrapAdmin(ctx context.Context, email, password, name string) (bool, error) {
	email = normEmail(email)
	name = strings.TrimSpace(name)
	if msg := accountProblems(email, password, name); msg != "" {
		return false, errors.New(msg)
	}
	acc, _, err := s.store.AccountByEmail(ctx, email)
	if err == nil {
		if acc.Role != store.RoleAdmin {
			return false, errors.New("diese E-Mail gehört schon einem Kundenkonto")
		}
		return false, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return false, err
	}
	if _, err := s.store.CreateAdmin(ctx, email, hash, name, s.now()); err != nil {
		if errors.Is(err, store.ErrAdminExists) {
			return false, nil
		}
		if errors.Is(err, store.ErrEmailTaken) {
			return false, errors.New("diese E-Mail gehört schon einem Kundenkonto")
		}
		return false, err
	}
	return true, nil
}

func (s *Server) checkPassword(r *http.Request, email, password string) (store.Account, error) {
	acc, hash, err := s.store.AccountByEmail(r.Context(), email)
	if errors.Is(err, store.ErrNotFound) {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return store.Account{}, errUnauth
	}
	if err != nil {
		return store.Account{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return store.Account{}, errUnauth
	}
	return acc, nil
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func accountProblems(email, password, name string) string {
	if !validEmail(email) {
		return "E-Mail ist ungültig"
	}
	if utf8.RuneCountInString(password) < 8 || len(password) > 72 {
		return "Passwort muss zwischen 8 und 72 Zeichen lang sein"
	}
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return "Name fehlt oder ist zu lang"
	}
	return ""
}

func normEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func validEmail(s string) bool {
	if len(s) < 3 || len(s) > 200 {
		return false
	}
	at := strings.IndexByte(s, '@')
	if at < 1 || at >= len(s)-1 {
		return false
	}
	domain := s[at+1:]
	if strings.Contains(domain, "@") || !strings.Contains(domain, ".") {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n")
}
