package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// MailSettings sind die Zugangsdaten des Mailservers.
type MailSettings struct {
	Host     string
	Port     int
	Username string
	Password string
	Sender   string
	TLSMode  string
}

// Ready sagt, ob Host, Port und Absender gesetzt sind.
func (m MailSettings) Ready() bool {
	return m.Host != "" && m.Port > 0 && m.Sender != ""
}

// MailSettings liest die gespeicherten Mailserver-Daten.
func (s *Store) MailSettings(ctx context.Context) (MailSettings, error) {
	var m MailSettings
	err := s.db.QueryRowContext(ctx, `
		SELECT host, port, username, password, sender, tls_mode FROM mail_settings WHERE id = 1`).
		Scan(&m.Host, &m.Port, &m.Username, &m.Password, &m.Sender, &m.TLSMode)
	if errors.Is(err, sql.ErrNoRows) {
		return MailSettings{Port: 587, TLSMode: "starttls"}, nil
	}
	return m, err
}

// SaveMailSettings speichert die Mailserver-Daten. Ein leeres Passwort behält das bisherige.
func (s *Store) SaveMailSettings(ctx context.Context, m MailSettings) error {
	current, err := s.MailSettings(ctx)
	if err != nil {
		return err
	}
	if m.Password == "" {
		m.Password = current.Password
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO mail_settings (id, host, port, username, password, sender, tls_mode)
		VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
		  host = excluded.host,
		  port = excluded.port,
		  username = excluded.username,
		  password = excluded.password,
		  sender = excluded.sender,
		  tls_mode = excluded.tls_mode`,
		m.Host, m.Port, m.Username, m.Password, m.Sender, m.TLSMode)
	return err
}

// ConfirmAccount markiert die E-Mail als bestätigt.
func (s *Store) ConfirmAccount(ctx context.Context, accountID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE accounts SET email_confirmed = 1 WHERE id = ?`, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// SaveConfirmation legt ein Bestätigungstoken an und ersetzt ein älteres desselben Kontos.
func (s *Store) SaveConfirmation(ctx context.Context, accountID, token string, expires time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM email_confirmations WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO email_confirmations (token_hash, account_id, expires_at) VALUES (?, ?, ?)`,
		hashToken(token), accountID, millis(expires)); err != nil {
		return err
	}
	return tx.Commit()
}

// ConsumeConfirmation löst ein gültiges Token ein und bestätigt das Konto.
func (s *Store) ConsumeConfirmation(ctx context.Context, token string, now time.Time) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()

	var accountID string
	err = tx.QueryRowContext(ctx, `
		SELECT account_id FROM email_confirmations WHERE token_hash = ? AND expires_at > ?`,
		hashToken(token), millis(now)).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE accounts SET email_confirmed = 1 WHERE id = ?`, accountID); err != nil {
		return Account{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM email_confirmations WHERE account_id = ?`, accountID); err != nil {
		return Account{}, err
	}
	if err := tx.Commit(); err != nil {
		return Account{}, err
	}
	return s.Account(ctx, accountID)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
