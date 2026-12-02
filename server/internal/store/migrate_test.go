package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"screeno/server/internal/schedule"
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
	days, err := schedule.ParseWeekdays([]string{"mon"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := st.CreateWindow(context.Background(), accountID, Window{
		GroupID:     groupID,
		Name:        "Früh",
		Weekdays:    int(days),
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
	if err := st.DeleteWindow(context.Background(), accountID, groupID, created.ID); err != nil {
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
	var role string
	if err := st.db.QueryRow(`SELECT role FROM accounts WHERE id = ?`, accountID).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if role != RoleCustomer {
		t.Fatalf("role %q", role)
	}
}
