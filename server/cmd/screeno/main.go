package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"screeno/server/internal/api"
	"screeno/server/internal/store"
)

func main() {
	addr := env("SCREEN_ADDR", ":8090")
	dataDir := env("SCREEN_DATA", "data")
	dbPath := env("SCREEN_DB", filepath.Join(dataDir, "screeno.db"))
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		slog.Error("datenverzeichnis", "err", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		slog.Error("datenverzeichnis", "err", err)
		os.Exit(1)
	}

	st, err := store.Open(dbPath)
	if err != nil {
		slog.Error("datenbank", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	srv := api.New(st, dataDir)
	srv.SetPublicURL(os.Getenv("SCREEN_PUBLIC_URL"))
	if err := bootstrapAdmin(srv); err != nil {
		slog.Error("admin", "err", err)
		os.Exit(1)
	}
	n, err := st.AdminCount(context.Background())
	if err != nil {
		slog.Error("admin", "err", err)
		os.Exit(1)
	}
	if n == 0 {
		slog.Info("einrichtung", "hinweis", "noch kein administrator")
	}

	slog.Info("screeno", "addr", addr, "data", dataDir)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		slog.Error("http", "err", err)
		os.Exit(1)
	}
}

func bootstrapAdmin(srv *api.Server) error {
	email := os.Getenv("SCREEN_ADMIN_EMAIL")
	password := os.Getenv("SCREEN_ADMIN_PASSWORD")
	if email == "" && password == "" {
		return nil
	}
	if email == "" || password == "" {
		return errors.New("SCREEN_ADMIN_EMAIL und SCREEN_ADMIN_PASSWORD gehören zusammen")
	}
	created, err := srv.BootstrapAdmin(context.Background(), email, password, env("SCREEN_ADMIN_NAME", "Plattform"))
	if err != nil {
		return err
	}
	if created {
		slog.Info("admin angelegt")
	}
	return nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
