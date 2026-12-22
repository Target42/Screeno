//go:build windows

package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/svc"
)

const serviceName = "Screeno"

func isWindowsService() (bool, error) {
	return svc.IsWindowsService()
}

func runService() error {
	if err := prepareService(); err != nil {
		return err
	}
	return svc.Run(serviceName, serviceHandler{})
}

func prepareService() error {
	dataDir := programDataDir()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	cfg := os.Getenv("SCREEN_CONFIG")
	if cfg == "" {
		cfg = filepath.Join(dataDir, "server.env")
	}
	if err := loadEnvFile(cfg); err != nil && !os.IsNotExist(err) {
		return err
	}
	if os.Getenv("SCREEN_DATA") == "" {
		if err := os.Setenv("SCREEN_DATA", dataDir); err != nil {
			return err
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		path := dir
		if cur := os.Getenv("PATH"); cur != "" {
			path += string(os.PathListSeparator) + cur
		}
		_ = os.Setenv("PATH", path)
	}
	logPath := filepath.Join(env("SCREEN_DATA", dataDir), "screeno.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("log: %w", err)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(f, nil)))
	return nil
}

func programDataDir() string {
	if v := os.Getenv("ProgramData"); v != "" {
		return filepath.Join(v, "Screeno")
	}
	return `C:\ProgramData\Screeno`
}

type serviceHandler struct{}

func (serviceHandler) Execute(_ []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	app, err := startApp()
	if err != nil {
		slog.Error("start", "err", err)
		return false, 1
	}
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}

	for {
		select {
		case err := <-app.errc:
			_ = app.closeStore()
			if err != nil {
				slog.Error("http", "err", err)
				return false, 1
			}
			return false, 0
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				if err := app.shutdown(); err != nil {
					slog.Error("stop", "err", err)
					return false, 1
				}
				return false, 0
			}
		}
	}
}
