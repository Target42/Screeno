package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnvFileSetsMissingKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.env")
	body := "# Screeno\nSCREEN_ADDR=:18091\nSCREEN_DATA=C:\\ProgramData\\Screeno\n\nSCREEN_PUBLIC_URL=\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SCREEN_ADDR", "")
	t.Setenv("SCREEN_DATA", "behalten")
	t.Setenv("SCREEN_PUBLIC_URL", "")
	if err := loadEnvFile(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("SCREEN_ADDR"); got != ":18091" {
		t.Fatalf("SCREEN_ADDR %q", got)
	}
	if got := os.Getenv("SCREEN_DATA"); got != "behalten" {
		t.Fatalf("SCREEN_DATA %q", got)
	}
	if got := os.Getenv("SCREEN_PUBLIC_URL"); got != "" {
		t.Fatalf("SCREEN_PUBLIC_URL %q", got)
	}
}
