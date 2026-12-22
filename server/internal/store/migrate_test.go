package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestUpgradeFromV1KeepsStandardLoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	raw, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	if err := execScript(raw, schemaV1); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	accountID := newID()
	groupID := newID()
	mediaID := newID()
	if _, err := raw.Exec(`INSERT INTO accounts (id, email, password_hash, name, created_at) VALUES (?, ?, ?, ?, ?)`,
		accountID, "alt@example.de", "x", "Alt", now); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO device_groups (id, account_id, name, created_at) VALUES (?, ?, ?, ?)`,
		groupID, accountID, "Alle Geräte", now); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO media (
		id, account_id, original_name, format, landscape_path, portrait_path, source_width, source_height, created_at
	) VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?)`,
		mediaID, accountID, "alt.png", "png", "media/x/a.png", 10, 10, now); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO loop_items (id, group_id, position, media_id, duration_seconds) VALUES (?, ?, ?, ?, ?)`,
		newID(), groupID, 0, mediaID, 10); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rows, err := st.Loop(context.Background(), groupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].MediaID != mediaID || rows[0].DurationSeconds != 10 {
		t.Fatalf("loop %+v", rows)
	}
	var playlistName string
	if err := st.db.QueryRow(`
		SELECT pl.name FROM playlists pl
		JOIN plans p ON p.playlist_id = pl.id
		WHERE p.group_id = ? AND p.start_date IS NULL`, groupID).Scan(&playlistName); err != nil {
		t.Fatal(err)
	}
	if playlistName != "Standard" {
		t.Fatalf("playlist %s", playlistName)
	}
	var planID string
	if err := st.db.QueryRow(`SELECT id FROM plans WHERE group_id = ? AND start_date IS NULL`, groupID).Scan(&planID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetDayMode(context.Background(), accountID, planID, 0, "own"); err != nil {
		t.Fatal(err)
	}
	created, err := st.CreatePlanWindow(context.Background(), accountID, PlanWindow{
		PlanID:      planID,
		Name:        "Früh",
		Weekday:     0,
		StartMinute: 8 * 60,
		EndMinute:   12 * 60,
	}, []LoopDraft{{MediaID: mediaID, DurationSeconds: 8}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err = st.Loop(context.Background(), groupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].DurationSeconds != 10 {
		t.Fatalf("standard loop changed: %+v", rows)
	}
	if err := st.DeletePlanWindow(context.Background(), accountID, groupID, created.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM loop_items WHERE window_id IS NOT NULL`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d window items left", left)
	}
	var orientation int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('devices') WHERE name = 'orientation'`).Scan(&orientation); err != nil {
		t.Fatal(err)
	}
	if orientation != 1 {
		t.Fatal("orientation column missing after upgrade")
	}
	var screenWidth int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('devices') WHERE name = 'screen_width'`).Scan(&screenWidth); err != nil {
		t.Fatal(err)
	}
	if screenWidth != 1 {
		t.Fatal("screen size column missing after upgrade")
	}
	var deviceName int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('devices') WHERE name = 'name'`).Scan(&deviceName); err != nil {
		t.Fatal(err)
	}
	if deviceName != 1 {
		t.Fatal("device name column missing after upgrade")
	}
	var logUpload int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('devices') WHERE name = 'log_upload'`).Scan(&logUpload); err != nil {
		t.Fatal(err)
	}
	if logUpload != 1 {
		t.Fatal("log upload column missing after upgrade")
	}
	var logsTable int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'device_logs'`).Scan(&logsTable); err != nil {
		t.Fatal(err)
	}
	if logsTable != 1 {
		t.Fatal("device_logs table missing after upgrade")
	}
	var role string
	if err := st.db.QueryRow(`SELECT role FROM accounts WHERE id = ?`, accountID).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if role != RoleCustomer {
		t.Fatalf("role %q", role)
	}
	var title string
	if err := st.db.QueryRow(`SELECT title FROM accounts WHERE id = ?`, accountID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Alt" {
		t.Fatalf("title %q", title)
	}
}
