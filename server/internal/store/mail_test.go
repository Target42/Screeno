package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestSearchCustomers(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if _, err := st.CreateAccount(ctx, "nord@example.de", "x", "Bäckerei Nord", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAccount(ctx, "sued@example.de", "x", "Café Süd", time.Now()); err != nil {
		t.Fatal(err)
	}
	list, total, err := st.SearchCustomers(ctx, "nord", 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(list) != 1 || list[0].Email != "nord@example.de" {
		t.Fatalf("search %+v total %d", list, total)
	}
	list, total, err = st.SearchCustomers(ctx, "", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(list) != 1 {
		t.Fatalf("page %+v total %d", list, total)
	}
}

func TestMailSettingsAndConfirmation(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	cfg, err := st.MailSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Ready() || cfg.Port != 587 || cfg.TLSMode != "starttls" {
		t.Fatalf("default %+v", cfg)
	}
	if err := st.SaveMailSettings(ctx, MailSettings{
		Host: "smtp.example.de", Port: 587, Username: "screeno", Password: "geheim",
		Sender: "noreply@example.de", TLSMode: "starttls",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMailSettings(ctx, MailSettings{
		Host: "smtp.example.de", Port: 465, Username: "screeno", Sender: "noreply@example.de", TLSMode: "tls",
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = st.MailSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Ready() || cfg.Port != 465 || cfg.Password != "geheim" || cfg.TLSMode != "tls" {
		t.Fatalf("saved %+v", cfg)
	}

	acc, err := st.CreateAccount(ctx, "neu@example.de", "x", "Neu", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if acc.EmailConfirmed {
		t.Fatal("new account confirmed")
	}
	if err := st.SaveConfirmation(ctx, acc.ID, "token-1", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := st.ConsumeConfirmation(ctx, "token-1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != acc.ID || !got.EmailConfirmed {
		t.Fatalf("confirmed %+v", got)
	}
	if _, err := st.ConsumeConfirmation(ctx, "token-1", time.Now()); err != ErrNotFound {
		t.Fatalf("reuse %v", err)
	}
}
