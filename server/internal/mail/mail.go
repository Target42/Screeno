// Package mail verschickt einfache Textmails über SMTP.
package mail

import (
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"

	"screeno/server/internal/store"
)

// ErrNotReady heißt, der Mailserver ist nicht eingerichtet.
var ErrNotReady = errors.New("mail: not ready")

// Send schickt eine Textmail mit den gespeicherten Serverdaten.
func Send(cfg store.MailSettings, to, subject, body string) error {
	if !cfg.Ready() {
		return ErrNotReady
	}
	from := cfg.Sender
	msg := strings.Join([]string{
		"From: " + from,
		"To: " + to,
		"Subject: " + mime.QEncoding.Encode("utf-8", subject),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"",
		body,
	}, "\r\n")
	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))
	switch cfg.TLSMode {
	case "tls":
		return sendTLS(addr, cfg, from, to, []byte(msg))
	case "none":
		return sendPlain(addr, cfg, from, to, []byte(msg), false)
	default:
		return sendPlain(addr, cfg, from, to, []byte(msg), true)
	}
}

func sendPlain(addr string, cfg store.MailSettings, from, to string, msg []byte, startTLS bool) error {
	conn, err := net.DialTimeout("tcp", addr, 15*time.Second)
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()
	if startTLS {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			return errors.New("mail: STARTTLS fehlt")
		}
		if err := client.StartTLS(&tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	return finish(client, cfg, from, to, msg)
}

func sendTLS(addr string, cfg store.MailSettings, from, to string, msg []byte) error {
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, &tls.Config{
		ServerName: cfg.Host, MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()
	return finish(client, cfg, from, to, msg)
}

func finish(client *smtp.Client, cfg store.MailSettings, from, to string, msg []byte) error {
	if cfg.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}
