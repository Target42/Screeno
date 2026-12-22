package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"screeno/server/internal/api"
	"screeno/server/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("screeno", "err", err)
		os.Exit(1)
	}
}

func run() error {
	if inService, err := isWindowsService(); err != nil {
		return err
	} else if inService {
		return runService()
	}
	return runConsole()
}

func runConsole() error {
	app, err := startApp()
	if err != nil {
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-app.errc:
		_ = app.closeStore()
		return err
	case <-stop:
		return app.shutdown()
	}
}

type app struct {
	http  *http.Server
	store *store.Store
	errc  chan error
}

func startApp() (*app, error) {
	addr := env("SCREEN_ADDR", ":8090")
	dataDir := env("SCREEN_DATA", "data")
	dbPath := env("SCREEN_DB", filepath.Join(dataDir, "screeno.db"))
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return nil, err
	}

	srv := api.New(st, dataDir)
	srv.SetPublicURL(os.Getenv("SCREEN_PUBLIC_URL"))
	if err := bootstrapAdmin(srv); err != nil {
		_ = st.Close()
		return nil, err
	}
	n, err := st.AdminCount(context.Background())
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	if n == 0 {
		slog.Info("einrichtung", "hinweis", "noch kein administrator")
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	a := &app{http: httpSrv, store: st, errc: make(chan error, 1)}
	go func() {
		err := httpSrv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		a.errc <- err
	}()

	slog.Info("screeno", "addr", addr, "data", dataDir)
	return a, nil
}

func (a *app) shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	shutErr := a.http.Shutdown(ctx)
	serveErr := <-a.errc
	closeErr := a.closeStore()
	if shutErr != nil {
		return shutErr
	}
	if serveErr != nil {
		return serveErr
	}
	return closeErr
}

func (a *app) closeStore() error {
	if a.store == nil {
		return nil
	}
	err := a.store.Close()
	a.store = nil
	return err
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
