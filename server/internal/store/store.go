// Package store speichert Konten, Geräte, Medien und Schleifen.
//
// SQLite reicht für eine Serverinstanz. Sobald mehrere Prozesse gleichzeitig
// schreiben, wandert dieses Schema nach PostgreSQL. Die Zeiten liegen als
// Unix-Millisekunden, damit der Vergleich nicht an der Textdarstellung hängt.
package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"screeno/server/internal/domain"
	"screeno/server/internal/place"

	_ "modernc.org/sqlite"
)

const deviceCols = `id, secret, account_id, group_id, last_seen_at, paired_at, created_at, orientation, bottom_edge, address, latitude, longitude, timezone, screen_width, screen_height, software_version, board, software_built, name, disk_free_bytes, disk_total_bytes, image_count, video_count, margin_mode, margin_text, margin_url, margin_color, log_upload`

const accountCols = `id, email, name, title, role, created_at, address, latitude, longitude, timezone, email_confirmed`

const accountColsA = `a.id, a.email, a.name, a.title, a.role, a.created_at, a.address, a.latitude, a.longitude, a.timezone, a.email_confirmed`

var (
	// ErrNotFound heißt, der Datensatz fehlt oder gehört jemand anderem.
	ErrNotFound = errors.New("store: not found")
	// ErrEmailTaken heißt, die E-Mail ist schon registriert.
	ErrEmailTaken = errors.New("store: email taken")
	// ErrSecretMismatch heißt, die UUID ist bekannt, das Geheimnis aber nicht.
	ErrSecretMismatch = errors.New("store: secret")
	// ErrMediaOwner heißt, das Medium gehört nicht zum Account der Gruppe.
	ErrMediaOwner = errors.New("store: media owner")
	// ErrGone heißt, das Gerät wurde zwischen Prüfen und Schreiben schon gekoppelt.
	ErrGone = errors.New("store: gone")
	// ErrOverlap heißt, die Uhrzeit gilt gleichzeitig mit einer anderen desselben Tages.
	ErrOverlap = errors.New("store: overlap")
	// ErrTooMany heißt, der Plan hat schon die Obergrenze an Uhrzeiten.
	ErrTooMany = errors.New("store: too many windows")
	// ErrTooManyPeriods heißt, die Gruppe hat schon die Obergrenze an Zeiträumen.
	ErrTooManyPeriods = errors.New("store: too many periods")
	// ErrDay heißt, der Tag hat keine eigene Schleife.
	ErrDay = errors.New("store: day")
	// ErrDate heißt, der Zeitraum ist ungültig.
	ErrDate = errors.New("store: date")
	// ErrAdminExists heißt, es gibt schon einen Administrator.
	ErrAdminExists = errors.New("store: admin exists")
	// ErrNameTaken heißt, ein anderes Gerät dieses Kontos trägt den Namen schon.
	ErrNameTaken = errors.New("store: name taken")
	// ErrUnnamed heißt, das Gerät hat keinen Namen, den man zuordnen kann.
	ErrUnnamed = errors.New("store: unnamed")
	// ErrPlaylistName heißt, eine andere Schleife der Gruppe trägt den Namen schon.
	ErrPlaylistName = errors.New("store: playlist name")
	// ErrPlaylistKept heißt, die Schleife ist die Vorgabe eines Plans und bleibt.
	ErrPlaylistKept = errors.New("store: playlist kept")
	// ErrTooManyPlaylists heißt, die Gruppe hat schon die Obergrenze an Schleifen.
	ErrTooManyPlaylists = errors.New("store: too many playlists")
)

const (
	// RoleAdmin ist das Konto der Plattform.
	RoleAdmin = "admin"
	// RoleCustomer ist ein Kundenkonto.
	RoleCustomer = "customer"
)

// Account ist ein Konto ohne Passwort.
// Role ist RoleAdmin für die Plattform oder RoleCustomer für einen Betrieb.
type Account struct {
	ID             string
	Email          string
	Name           string
	Title          string
	Role           string
	CreatedAt      time.Time
	Place          place.Place
	EmailConfirmed bool
}

// Group ist eine Gerätegruppe eines Kunden. Place ist der Standortvorschlag der Gruppe.
type Group struct {
	ID        string
	AccountID string
	Name      string
	CreatedAt time.Time
	Place     place.Place
}

// Device ist ein Pi. AccountID ist leer, solange er ungepaart ist.
// Name ist die Bezeichnung des Kunden. Die ID bleibt die technische Kennung des Pis.
// Place ist der gespeicherte Standort des Displays, Orientation die Ausrichtung.
type Device struct {
	ID              string
	Name            string
	Secret          string
	AccountID       string
	GroupID         string
	LastSeen        time.Time
	PairedAt        time.Time
	HasPair         bool
	CreatedAt       time.Time
	Orientation     string
	BottomEdge      string
	Place           place.Place
	ScreenWidth     int
	ScreenHeight    int
	SoftwareVersion string
	Board           string
	SoftwareBuilt   string
	// DiskFree ist der freie Platz der Datenpartition in Byte. Nil, solange das Gerät ihn nicht gemeldet hat.
	DiskFree   *int64
	DiskTotal  *int64
	ImageCount *int64
	VideoCount *int64
	// MarginMode ist off, text oder qr. Der Player setzt Text und QR in die freien Balken.
	MarginMode  string
	MarginText  string
	MarginURL   string
	MarginColor string
	// LogUpload heißt, das Gerät schickt bei Fehlern einen Ausschnitt seines Logs.
	LogUpload bool
}

// DeviceLog ist ein vom Gerät geschickter Log-Ausschnitt.
type DeviceLog struct {
	ID        string
	DeviceID  string
	CreatedAt time.Time
	Reason    string
	Body      string
}

// Media ist ein gespeichertes Bild oder Video. PortraitPath ist leer, wenn es keine Hochkantfassung gibt.
type Media struct {
	ID            string
	AccountID     string
	OriginalName  string
	Format        string
	LandscapePath string
	PortraitPath  string
	SourceWidth   int
	SourceHeight  int
	DurationMs    int
	CreatedAt     time.Time
}

// LoopDraft ist ein Eintrag, den der Kunde in die Schleife setzt. Die Position vergibt der Store.
type LoopDraft struct {
	MediaID         string
	DurationSeconds int
}

// LoopRow ist ein Eintrag, wie ihn Gerät und Oberfläche lesen.
type LoopRow struct {
	Position        int
	MediaID         string
	DurationSeconds int
	HasPortrait     bool
	DurationMs      int
	SourceWidth     int
	SourceHeight    int
}

// Store ist die geöffnete Datenbank. Eine Verbindung, damit SQLite sich nicht selbst blockiert.
type Store struct {
	db *sql.DB
}

// Open öffnet die Datei oder legt sie an und spielt das Schema ein.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		return nil, fmt.Errorf("sqlite open: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db}
	if err := s.init(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close gibt die Datenbank frei.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) init() error {
	if _, err := s.db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		return fmt.Errorf("foreign_keys: %w", err)
	}
	if _, err := s.db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		return fmt.Errorf("busy_timeout: %w", err)
	}
	var fk int
	if err := s.db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil {
		return err
	}
	if fk != 1 {
		return errors.New("sqlite: foreign_keys aus")
	}
	if err := s.db.Ping(); err != nil {
		return fmt.Errorf("ping: %w", err)
	}
	return migrate(s.db)
}

func migrate(db *sql.DB) error {
	version, err := schemaVersion(db)
	if err != nil {
		return err
	}
	if version < 1 {
		if err := execScript(db, schemaV1); err != nil {
			return err
		}
		version = 1
	}
	if version < 2 {
		if err := migrateV2(db); err != nil {
			return err
		}
	}
	if version < 3 {
		if err := migrateV3(db); err != nil {
			return err
		}
	}
	if version < 4 {
		if err := migrateV4(db); err != nil {
			return err
		}
	}
	if version < 5 {
		if err := migrateV5(db); err != nil {
			return err
		}
	}
	if version < 6 {
		if err := migrateV6(db); err != nil {
			return err
		}
	}
	if version < 7 {
		if err := migrateV7(db); err != nil {
			return err
		}
	}
	if version < 8 {
		if err := migrateV8(db); err != nil {
			return err
		}
	}
	if version < 9 {
		if err := migrateV9(db); err != nil {
			return err
		}
	}
	if version < 10 {
		if err := migrateV10(db); err != nil {
			return err
		}
	}
	if version < 11 {
		if err := migrateV11(db); err != nil {
			return err
		}
	}
	if version < 12 {
		if err := migrateV12(db); err != nil {
			return err
		}
	}
	if version < 13 {
		if err := migrateV13(db); err != nil {
			return err
		}
	}
	if version < 14 {
		if err := migrateV14(db); err != nil {
			return err
		}
	}
	if version < 15 {
		if err := migrateV15(db); err != nil {
			return err
		}
	}
	if version < 16 {
		if err := migrateV16(db); err != nil {
			return err
		}
	}
	if version < 17 {
		if err := migrateV17(db); err != nil {
			return err
		}
	}
	if version < 18 {
		if err := migrateV18(db); err != nil {
			return err
		}
	}
	return nil
}

func migrateV18(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN margin_color TEXT NOT NULL DEFAULT '#000000'`,
		`INSERT INTO schema_migrations (version) VALUES (18)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v18: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV17(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE accounts ADD COLUMN email_confirmed INTEGER NOT NULL DEFAULT 1`,
		`CREATE TABLE mail_settings (
		  id INTEGER PRIMARY KEY CHECK (id = 1),
		  host TEXT NOT NULL DEFAULT '',
		  port INTEGER NOT NULL DEFAULT 587,
		  username TEXT NOT NULL DEFAULT '',
		  password TEXT NOT NULL DEFAULT '',
		  sender TEXT NOT NULL DEFAULT '',
		  tls_mode TEXT NOT NULL DEFAULT 'starttls'
		)`,
		`INSERT INTO mail_settings (id) VALUES (1)`,
		`CREATE TABLE email_confirmations (
		  token_hash TEXT PRIMARY KEY,
		  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
		  expires_at INTEGER NOT NULL
		)`,
		`INSERT INTO schema_migrations (version) VALUES (17)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v17: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV16(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN log_upload INTEGER NOT NULL DEFAULT 0`,
		`CREATE TABLE device_logs (
		  id TEXT PRIMARY KEY,
		  device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
		  created_at INTEGER NOT NULL,
		  reason TEXT NOT NULL DEFAULT '',
		  body TEXT NOT NULL
		)`,
		`CREATE INDEX idx_device_logs_device ON device_logs (device_id, created_at)`,
		`INSERT INTO schema_migrations (version) VALUES (16)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v16: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV15(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE accounts ADD COLUMN title TEXT NOT NULL DEFAULT ''`,
		`UPDATE accounts SET title = name WHERE title = ''`,
		`INSERT INTO schema_migrations (version) VALUES (15)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v15: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV14(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN margin_mode TEXT NOT NULL DEFAULT 'off'`,
		`ALTER TABLE devices ADD COLUMN margin_text TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE devices ADD COLUMN margin_url TEXT NOT NULL DEFAULT ''`,
		`INSERT INTO schema_migrations (version) VALUES (14)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v14: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV13(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN disk_free_bytes INTEGER`,
		`ALTER TABLE devices ADD COLUMN disk_total_bytes INTEGER`,
		`ALTER TABLE devices ADD COLUMN image_count INTEGER`,
		`ALTER TABLE devices ADD COLUMN video_count INTEGER`,
		`INSERT INTO schema_migrations (version) VALUES (13)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v13: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV12(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`ALTER TABLE media ADD COLUMN duration_ms INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("migrate v12: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (12)`); err != nil {
		return fmt.Errorf("migrate v12: %w", err)
	}
	return tx.Commit()
}

func schemaVersion(db *sql.DB) (int, error) {
	var name string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var version sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, err
	}
	if !version.Valid {
		return 0, nil
	}
	return int(version.Int64), nil
}

func execScript(db *sql.DB, script string) error {
	for _, stmt := range strings.Split(script, ";") {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func migrateV2(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`CREATE TABLE windows (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL REFERENCES device_groups(id),
			name TEXT NOT NULL,
			weekdays INTEGER NOT NULL,
			start_minute INTEGER NOT NULL,
			end_minute INTEGER NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX idx_windows_group ON windows (group_id, start_minute, id)`,
		`CREATE TABLE loop_items_v2 (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL REFERENCES device_groups(id),
			window_id TEXT REFERENCES windows(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			media_id TEXT NOT NULL REFERENCES media(id),
			duration_seconds INTEGER NOT NULL
		)`,
		`INSERT INTO loop_items_v2 (id, group_id, window_id, position, media_id, duration_seconds)
			SELECT id, group_id, NULL, position, media_id, duration_seconds FROM loop_items`,
		`DROP TABLE loop_items`,
		`ALTER TABLE loop_items_v2 RENAME TO loop_items`,
		`CREATE UNIQUE INDEX idx_loop_standard ON loop_items (group_id, position) WHERE window_id IS NULL`,
		`CREATE UNIQUE INDEX idx_loop_window ON loop_items (window_id, position) WHERE window_id IS NOT NULL`,
		`CREATE INDEX idx_loop_group ON loop_items (group_id, window_id, position)`,
		`INSERT INTO schema_migrations (version) VALUES (2)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v2: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV3(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE accounts ADD COLUMN address TEXT`,
		`ALTER TABLE accounts ADD COLUMN latitude REAL`,
		`ALTER TABLE accounts ADD COLUMN longitude REAL`,
		`ALTER TABLE accounts ADD COLUMN timezone TEXT`,
		`ALTER TABLE device_groups ADD COLUMN address TEXT`,
		`ALTER TABLE device_groups ADD COLUMN latitude REAL`,
		`ALTER TABLE device_groups ADD COLUMN longitude REAL`,
		`ALTER TABLE device_groups ADD COLUMN timezone TEXT`,
		`ALTER TABLE devices ADD COLUMN orientation TEXT NOT NULL DEFAULT 'landscape'`,
		`ALTER TABLE devices ADD COLUMN bottom_edge TEXT`,
		`ALTER TABLE devices ADD COLUMN address TEXT`,
		`ALTER TABLE devices ADD COLUMN latitude REAL`,
		`ALTER TABLE devices ADD COLUMN longitude REAL`,
		`ALTER TABLE devices ADD COLUMN timezone TEXT`,
		`INSERT INTO schema_migrations (version) VALUES (3)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v3: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV4(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`ALTER TABLE accounts ADD COLUMN role TEXT NOT NULL DEFAULT 'customer'`); err != nil {
		return fmt.Errorf("migrate v4: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (4)`); err != nil {
		return fmt.Errorf("migrate v4: %w", err)
	}
	return tx.Commit()
}

func migrateV6(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN screen_width INTEGER`,
		`ALTER TABLE devices ADD COLUMN screen_height INTEGER`,
		`INSERT INTO schema_migrations (version) VALUES (6)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v6: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV10(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN name TEXT NOT NULL DEFAULT ''`,
		`INSERT INTO schema_migrations (version) VALUES (10)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v10: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV11(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`CREATE TABLE playlists (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL REFERENCES device_groups(id),
			name TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX idx_playlists_group ON playlists (group_id, created_at, id)`,
		`ALTER TABLE loop_items ADD COLUMN playlist_id TEXT REFERENCES playlists(id)`,
		`ALTER TABLE plan_days ADD COLUMN playlist_id TEXT REFERENCES playlists(id)`,
		`ALTER TABLE plan_windows ADD COLUMN playlist_id TEXT REFERENCES playlists(id)`,
		`ALTER TABLE plans ADD COLUMN playlist_id TEXT REFERENCES playlists(id)`,
		`DROP INDEX idx_loop_standard`,
		`CREATE UNIQUE INDEX idx_loop_standard ON loop_items (group_id, position) WHERE plan_id IS NULL AND weekday IS NULL AND window_id IS NULL AND playlist_id IS NULL`,
		`CREATE UNIQUE INDEX idx_loop_playlist ON loop_items (playlist_id, position) WHERE playlist_id IS NOT NULL`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
	}
	if err := migrateNamedLoops(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (11)`); err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	return tx.Commit()
}

// migrateNamedLoops hebt vorhandene Schleifen in benannte Listen.
// Die bisherige Standard-Schleife heißt „Standard“. Tage, Uhrzeiten und
// Zeiträume mit eigenen Bildern bekommen eine Liste und verweisen nur noch darauf.
func migrateNamedLoops(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id FROM device_groups ORDER BY created_at, id`)
	if err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	var groups []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("migrate v11: %w", err)
		}
		groups = append(groups, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("migrate v11: %w", err)
	}
	rows.Close()

	now := time.Now().UTC().UnixMilli()
	for _, groupID := range groups {
		used := map[string]struct{}{}
		standardID := newID()
		standardName := takePlaylistName(used, standardPlaylistName)
		if _, err := tx.Exec(`
			INSERT INTO playlists (id, group_id, name, created_at) VALUES (?, ?, ?, ?)`,
			standardID, groupID, standardName, now); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		var planID string
		err := tx.QueryRow(`SELECT id FROM plans WHERE group_id = ? AND start_date IS NULL`, groupID).Scan(&planID)
		if errors.Is(err, sql.ErrNoRows) {
			planID = newID()
			if _, err := tx.Exec(`
				INSERT INTO plans (id, group_id, name, start_date, end_date, created_at)
				VALUES (?, ?, '', NULL, NULL, ?)`, planID, groupID, now); err != nil {
				return fmt.Errorf("migrate v11: %w", err)
			}
		} else if err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`UPDATE plans SET playlist_id = ? WHERE id = ?`, standardID, planID); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`
			UPDATE loop_items SET playlist_id = ?
			WHERE group_id = ? AND plan_id IS NULL AND weekday IS NULL AND window_id IS NULL AND playlist_id IS NULL`,
			standardID, groupID); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if err := migrateDayLoops(tx, groupID, used, now); err != nil {
			return err
		}
		if err := migrateWindowLoops(tx, groupID, used, now); err != nil {
			return err
		}
		if err := migratePeriodLoops(tx, groupID, used, now); err != nil {
			return err
		}
	}
	return nil
}

func migrateDayLoops(tx *sql.Tx, groupID string, used map[string]struct{}, now int64) error {
	rows, err := tx.Query(`
		SELECT d.plan_id, d.weekday, p.name
		FROM plan_days d
		JOIN plans p ON p.id = d.plan_id
		WHERE p.group_id = ? AND d.mode = 'own' AND d.playlist_id IS NULL
		ORDER BY p.start_date IS NULL DESC, d.plan_id, d.weekday`, groupID)
	if err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	defer rows.Close()
	type dayRef struct {
		planID  string
		weekday int
		plan    string
	}
	var days []dayRef
	for rows.Next() {
		var day dayRef
		if err := rows.Scan(&day.planID, &day.weekday, &day.plan); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		days = append(days, day)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	for _, day := range days {
		var n int
		if err := tx.QueryRow(`
			SELECT COUNT(*) FROM loop_items
			WHERE plan_id = ? AND weekday = ? AND window_id IS NULL`, day.planID, day.weekday).Scan(&n); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if n == 0 {
			continue
		}
		base := "Schleife"
		if day.weekday >= 0 && day.weekday < len(migrateWeekdayNames) {
			base = migrateWeekdayNames[day.weekday]
		}
		if strings.TrimSpace(day.plan) != "" {
			base = strings.TrimSpace(day.plan) + " " + base
		}
		id := newID()
		name := takePlaylistName(used, base)
		if _, err := tx.Exec(`
			INSERT INTO playlists (id, group_id, name, created_at) VALUES (?, ?, ?, ?)`,
			id, groupID, name, now); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`
			UPDATE loop_items SET playlist_id = ?, plan_id = NULL, weekday = NULL
			WHERE plan_id = ? AND weekday = ? AND window_id IS NULL`,
			id, day.planID, day.weekday); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`
			UPDATE plan_days SET playlist_id = ? WHERE plan_id = ? AND weekday = ?`,
			id, day.planID, day.weekday); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
	}
	return nil
}

func migrateWindowLoops(tx *sql.Tx, groupID string, used map[string]struct{}, now int64) error {
	rows, err := tx.Query(`
		SELECT w.id, w.name
		FROM plan_windows w
		JOIN plans p ON p.id = w.plan_id
		WHERE p.group_id = ? AND w.playlist_id IS NULL
		ORDER BY w.created_at, w.id`, groupID)
	if err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	defer rows.Close()
	type winRef struct {
		id   string
		name string
	}
	var wins []winRef
	for rows.Next() {
		var w winRef
		if err := rows.Scan(&w.id, &w.name); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		wins = append(wins, w)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	for _, w := range wins {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM loop_items WHERE window_id = ?`, w.id).Scan(&n); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if n == 0 {
			continue
		}
		id := newID()
		name := takePlaylistName(used, w.name)
		if _, err := tx.Exec(`
			INSERT INTO playlists (id, group_id, name, created_at) VALUES (?, ?, ?, ?)`,
			id, groupID, name, now); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`
			UPDATE loop_items SET playlist_id = ?, window_id = NULL WHERE window_id = ?`,
			id, w.id); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`UPDATE plan_windows SET playlist_id = ? WHERE id = ?`, id, w.id); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
	}
	return nil
}

func migratePeriodLoops(tx *sql.Tx, groupID string, used map[string]struct{}, now int64) error {
	rows, err := tx.Query(`
		SELECT id, name FROM plans
		WHERE group_id = ? AND start_date IS NOT NULL AND playlist_id IS NULL
		ORDER BY start_date, id`, groupID)
	if err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	defer rows.Close()
	type periodRef struct {
		id   string
		name string
	}
	var periods []periodRef
	for rows.Next() {
		var p periodRef
		if err := rows.Scan(&p.id, &p.name); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		periods = append(periods, p)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("migrate v11: %w", err)
	}
	for _, p := range periods {
		var n int
		if err := tx.QueryRow(`
			SELECT COUNT(*) FROM loop_items
			WHERE plan_id = ? AND weekday IS NULL AND window_id IS NULL`, p.id).Scan(&n); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if n == 0 {
			continue
		}
		id := newID()
		name := takePlaylistName(used, p.name)
		if _, err := tx.Exec(`
			INSERT INTO playlists (id, group_id, name, created_at) VALUES (?, ?, ?, ?)`,
			id, groupID, name, now); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`
			UPDATE loop_items SET playlist_id = ?, plan_id = NULL
			WHERE plan_id = ? AND weekday IS NULL AND window_id IS NULL`,
			id, p.id); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
		if _, err := tx.Exec(`UPDATE plans SET playlist_id = ? WHERE id = ?`, id, p.id); err != nil {
			return fmt.Errorf("migrate v11: %w", err)
		}
	}
	return nil
}

func migrateV9(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN software_built TEXT NOT NULL DEFAULT ''`,
		`INSERT INTO schema_migrations (version) VALUES (9)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v9: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV8(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE devices ADD COLUMN software_version TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE devices ADD COLUMN board TEXT NOT NULL DEFAULT ''`,
		`INSERT INTO schema_migrations (version) VALUES (8)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v8: %w", err)
		}
	}
	return tx.Commit()
}

func migrateV7(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`CREATE TABLE plans (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL REFERENCES device_groups(id),
			name TEXT NOT NULL,
			start_date TEXT,
			end_date TEXT,
			created_at INTEGER NOT NULL
		)`,
		`CREATE UNIQUE INDEX idx_plans_standing ON plans (group_id) WHERE start_date IS NULL`,
		`CREATE INDEX idx_plans_group ON plans (group_id, start_date, id)`,
		`CREATE TABLE plan_days (
			plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
			weekday INTEGER NOT NULL CHECK (weekday BETWEEN 0 AND 6),
			mode TEXT NOT NULL CHECK (mode IN ('own', 'previous')),
			PRIMARY KEY (plan_id, weekday)
		)`,
		`CREATE TABLE plan_windows (
			id TEXT PRIMARY KEY,
			plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
			weekday INTEGER NOT NULL CHECK (weekday BETWEEN 0 AND 6),
			name TEXT NOT NULL,
			start_minute INTEGER NOT NULL,
			end_minute INTEGER NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX idx_plan_windows_day ON plan_windows (plan_id, weekday, start_minute, id)`,
		`CREATE TABLE loop_items_v3 (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL REFERENCES device_groups(id),
			plan_id TEXT REFERENCES plans(id) ON DELETE CASCADE,
			weekday INTEGER,
			window_id TEXT REFERENCES plan_windows(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			media_id TEXT NOT NULL REFERENCES media(id),
			duration_seconds INTEGER NOT NULL
		)`,
		`INSERT INTO plans (id, group_id, name, start_date, end_date, created_at)
			SELECT lower(hex(randomblob(16))), id, '', NULL, NULL, created_at FROM device_groups`,
		`INSERT INTO loop_items_v3 (id, group_id, plan_id, weekday, window_id, position, media_id, duration_seconds)
			SELECT id, group_id, NULL, NULL, NULL, position, media_id, duration_seconds
			FROM loop_items WHERE window_id IS NULL`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v7: %w", err)
		}
	}
	if err := convertOldWindows(tx); err != nil {
		return err
	}
	for _, stmt := range []string{
		`DROP TABLE loop_items`,
		`DROP TABLE windows`,
		`ALTER TABLE loop_items_v3 RENAME TO loop_items`,
		`CREATE UNIQUE INDEX idx_loop_standard ON loop_items (group_id, position) WHERE plan_id IS NULL AND weekday IS NULL AND window_id IS NULL`,
		`CREATE UNIQUE INDEX idx_loop_plan ON loop_items (plan_id, position) WHERE plan_id IS NOT NULL AND weekday IS NULL AND window_id IS NULL`,
		`CREATE UNIQUE INDEX idx_loop_day ON loop_items (plan_id, weekday, position) WHERE weekday IS NOT NULL AND window_id IS NULL`,
		`CREATE UNIQUE INDEX idx_loop_window ON loop_items (window_id, position) WHERE window_id IS NOT NULL`,
		`CREATE INDEX idx_loop_group ON loop_items (group_id, plan_id, weekday, position)`,
		`INSERT INTO schema_migrations (version) VALUES (7)`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v7: %w", err)
		}
	}
	return tx.Commit()
}

// convertOldWindows überführt die früheren mehrtägigen Fenster in Tage mit eigener Schleife.
// Ein Fenster über Mitternacht wird in den Abend des Tages und den Morgen des Folgetags geteilt.
func convertOldWindows(tx *sql.Tx) error {
	standing := map[string]string{}
	rows, err := tx.Query(`SELECT id, group_id FROM plans WHERE start_date IS NULL`)
	if err != nil {
		return fmt.Errorf("migrate v7: %w", err)
	}
	for rows.Next() {
		var id, groupID string
		if err := rows.Scan(&id, &groupID); err != nil {
			rows.Close()
			return fmt.Errorf("migrate v7: %w", err)
		}
		standing[groupID] = id
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("migrate v7: %w", err)
	}
	rows.Close()

	standards := map[string][]LoopDraft{}
	rows, err = tx.Query(`
		SELECT group_id, media_id, duration_seconds
		FROM loop_items WHERE window_id IS NULL
		ORDER BY group_id, position`)
	if err != nil {
		return fmt.Errorf("migrate v7: %w", err)
	}
	for rows.Next() {
		var groupID string
		var item LoopDraft
		if err := rows.Scan(&groupID, &item.MediaID, &item.DurationSeconds); err != nil {
			rows.Close()
			return fmt.Errorf("migrate v7: %w", err)
		}
		standards[groupID] = append(standards[groupID], item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("migrate v7: %w", err)
	}
	rows.Close()

	type oldItem struct {
		mediaID  string
		duration int
	}
	items := map[string][]oldItem{}
	rows, err = tx.Query(`
		SELECT window_id, media_id, duration_seconds
		FROM loop_items WHERE window_id IS NOT NULL
		ORDER BY window_id, position`)
	if err != nil {
		return fmt.Errorf("migrate v7: %w", err)
	}
	for rows.Next() {
		var windowID string
		var item oldItem
		if err := rows.Scan(&windowID, &item.mediaID, &item.duration); err != nil {
			rows.Close()
			return fmt.Errorf("migrate v7: %w", err)
		}
		items[windowID] = append(items[windowID], item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("migrate v7: %w", err)
	}
	rows.Close()

	rows, err = tx.Query(`SELECT id, group_id, name, weekdays, start_minute, end_minute, created_at FROM windows`)
	if err != nil {
		return fmt.Errorf("migrate v7: %w", err)
	}
	type oldWindow struct {
		id, groupID, name    string
		weekdays, start, end int
		created              int64
	}
	var olds []oldWindow
	for rows.Next() {
		var old oldWindow
		if err := rows.Scan(&old.id, &old.groupID, &old.name, &old.weekdays, &old.start, &old.end, &old.created); err != nil {
			rows.Close()
			return fmt.Errorf("migrate v7: %w", err)
		}
		olds = append(olds, old)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("migrate v7: %w", err)
	}
	rows.Close()

	type placed struct{ start, end int }
	taken := map[string][]placed{}
	copied := map[string]bool{}
	for _, old := range olds {
		id, groupID, name := old.id, old.groupID, old.name
		weekdays, start, end, created := old.weekdays, old.start, old.end, old.created
		planID := standing[groupID]
		if planID == "" {
			continue
		}
		if end == 0 && start > 0 {
			end = 24 * 60
		}
		if start == end || start < 0 || end < 0 {
			continue
		}
		type piece struct {
			day, start, end int
		}
		var pieces []piece
		for day := 0; day < 7; day++ {
			if weekdays&(1<<uint(day)) == 0 {
				continue
			}
			if start < end {
				pieces = append(pieces, piece{day, start, end})
				continue
			}
			pieces = append(pieces, piece{day, start, 24 * 60})
			if end > 0 {
				pieces = append(pieces, piece{(day + 1) % 7, 0, end})
			}
		}
		for _, piece := range pieces {
			key := fmt.Sprintf("%s:%d", planID, piece.day)
			clash := false
			for _, have := range taken[key] {
				if have.start < piece.end && piece.start < have.end {
					clash = true
					break
				}
			}
			if clash {
				continue
			}
			taken[key] = append(taken[key], placed{piece.start, piece.end})
			if !copied[key] {
				if _, err := tx.Exec(`
					INSERT INTO plan_days (plan_id, weekday, mode) VALUES (?, ?, 'own')
					ON CONFLICT (plan_id, weekday) DO UPDATE SET mode = 'own'`, planID, piece.day); err != nil {
					return fmt.Errorf("migrate v7: %w", err)
				}
				for i, item := range standards[groupID] {
					if _, err := tx.Exec(`
						INSERT INTO loop_items_v3 (id, group_id, plan_id, weekday, window_id, position, media_id, duration_seconds)
						VALUES (?, ?, ?, ?, NULL, ?, ?, ?)`,
						newID(), groupID, planID, piece.day, i, item.MediaID, item.DurationSeconds); err != nil {
						return fmt.Errorf("migrate v7: %w", err)
					}
				}
				copied[key] = true
			}
			windowID := newID()
			if _, err := tx.Exec(`
				INSERT INTO plan_windows (id, plan_id, weekday, name, start_minute, end_minute, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				windowID, planID, piece.day, name, piece.start, piece.end, created); err != nil {
				return fmt.Errorf("migrate v7: %w", err)
			}
			for i, item := range items[id] {
				if _, err := tx.Exec(`
					INSERT INTO loop_items_v3 (id, group_id, plan_id, weekday, window_id, position, media_id, duration_seconds)
					VALUES (?, ?, NULL, NULL, ?, ?, ?, ?)`,
					newID(), groupID, windowID, i, item.mediaID, item.duration); err != nil {
					return fmt.Errorf("migrate v7: %w", err)
				}
			}
		}
	}
	return nil
}

func migrateV5(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`ALTER TABLE accounts ADD COLUMN trade_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE accounts ADD COLUMN block_mode TEXT NOT NULL DEFAULT 'own'`,
		`CREATE TABLE account_blocks (
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			group_id TEXT NOT NULL,
			PRIMARY KEY (account_id, group_id)
		)`,
		`CREATE TABLE account_categories (
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			category_id TEXT NOT NULL,
			want INTEGER NOT NULL CHECK (want IN (0, 1)),
			PRIMARY KEY (account_id, category_id)
		)`,
		`INSERT INTO schema_migrations (version) VALUES (5)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v5: %w", err)
		}
	}
	return tx.Commit()
}

const schemaV1 = `
CREATE TABLE schema_migrations (
  version INTEGER PRIMARY KEY
);

CREATE TABLE accounts (
  id TEXT PRIMARY KEY,
  email TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  name TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE sessions (
  token TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id),
  expires_at INTEGER NOT NULL
);

CREATE TABLE device_groups (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id),
  name TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE devices (
  id TEXT PRIMARY KEY,
  secret TEXT NOT NULL,
  account_id TEXT REFERENCES accounts(id),
  group_id TEXT REFERENCES device_groups(id),
  last_seen_at INTEGER NOT NULL,
  paired_at INTEGER,
  created_at INTEGER NOT NULL
);

CREATE TABLE media (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id),
  original_name TEXT NOT NULL,
  format TEXT NOT NULL,
  landscape_path TEXT NOT NULL,
  portrait_path TEXT,
  source_width INTEGER NOT NULL,
  source_height INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE loop_items (
  id TEXT PRIMARY KEY,
  group_id TEXT NOT NULL REFERENCES device_groups(id),
  position INTEGER NOT NULL,
  media_id TEXT NOT NULL REFERENCES media(id),
  duration_seconds INTEGER NOT NULL,
  UNIQUE (group_id, position)
);

CREATE INDEX idx_devices_waiting ON devices (account_id, last_seen_at);
CREATE INDEX idx_loop_group ON loop_items (group_id, position);
CREATE INDEX idx_sessions_account ON sessions (account_id);

INSERT INTO schema_migrations (version) VALUES (1);
`

// CreateAccount legt das Konto und die Gruppe "Alle Geräte" an.
func (s *Store) CreateAccount(ctx context.Context, email, passwordHash, name string, now time.Time) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()

	acc := Account{ID: newID(), Email: email, Name: name, Title: name, Role: RoleCustomer, CreatedAt: now.UTC()}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO accounts (id, email, password_hash, name, title, role, created_at, email_confirmed) VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		acc.ID, acc.Email, passwordHash, acc.Name, acc.Title, acc.Role, millis(acc.CreatedAt))
	if isUnique(err) {
		return Account{}, ErrEmailTaken
	}
	if err != nil {
		return Account{}, err
	}
	groupID := newID()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO device_groups (id, account_id, name, created_at) VALUES (?, ?, ?, ?)`,
		groupID, acc.ID, domain.DefaultGroupName, millis(acc.CreatedAt))
	if err != nil {
		return Account{}, err
	}
	if _, err := ensureStanding(ctx, tx, groupID, acc.CreatedAt); err != nil {
		return Account{}, err
	}
	if err := tx.Commit(); err != nil {
		return Account{}, err
	}
	return acc, nil
}

// CreateAdmin legt das Konto der Plattform an. Es bekommt keine Gerätegruppe.
// ErrAdminExists, wenn schon ein Administrator existiert.
func (s *Store) CreateAdmin(ctx context.Context, email, passwordHash, name string, now time.Time) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()

	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE role = ?`, RoleAdmin).Scan(&n); err != nil {
		return Account{}, err
	}
	if n > 0 {
		return Account{}, ErrAdminExists
	}
	acc := Account{ID: newID(), Email: email, Name: name, Title: name, Role: RoleAdmin, CreatedAt: now.UTC(), EmailConfirmed: true}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO accounts (id, email, password_hash, name, title, role, created_at, email_confirmed) VALUES (?, ?, ?, ?, ?, ?, ?, 1)`,
		acc.ID, acc.Email, passwordHash, acc.Name, acc.Title, acc.Role, millis(acc.CreatedAt))
	if isUnique(err) {
		return Account{}, ErrEmailTaken
	}
	if err != nil {
		return Account{}, err
	}
	if err := tx.Commit(); err != nil {
		return Account{}, err
	}
	return acc, nil
}

// Account liefert ein Konto über seine ID.
func (s *Store) Account(ctx context.Context, id string) (Account, error) {
	return s.accountWhere(ctx, `id = ?`, id)
}

// SetAccountTitle speichert den öffentlichen Titel des Kunden, etwa den Firmennamen.
func (s *Store) SetAccountTitle(ctx context.Context, accountID, title string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE accounts SET title = ? WHERE id = ?`, title, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// Customers listet die Kundenkonten, dem Namen nach.
func (s *Store) Customers(ctx context.Context) ([]Account, error) {
	list, _, err := s.SearchCustomers(ctx, "", 0, 0)
	return list, err
}

// SearchCustomers sucht Kunden nach Name, Titel oder E-Mail.
// limit 0 liefert alle Treffer. total ist die Trefferzahl vor Offset und Limit.
func (s *Store) SearchCustomers(ctx context.Context, query string, offset, limit int) ([]Account, int, error) {
	where := `role = ?`
	args := []any{RoleCustomer}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + likeEscape(q) + "%"
		where += ` AND (name LIKE ? ESCAPE '\' OR title LIKE ? ESCAPE '\' OR email LIKE ? ESCAPE '\')`
		args = append(args, like, like, like)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	sqlText := `SELECT ` + accountCols + ` FROM accounts WHERE ` + where + ` ORDER BY name, email`
	if limit > 0 {
		sqlText += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	rows, err := s.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		acc, err := scanAccount(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, acc)
	}
	return out, total, rows.Err()
}

func likeEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// AdminCount zählt die Administratorkonten.
func (s *Store) AdminCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE role = ?`, RoleAdmin).Scan(&n)
	return n, err
}

func (s *Store) accountWhere(ctx context.Context, clause, arg string) (Account, error) {
	acc, err := scanAccount(s.db.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE `+clause, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return acc, err
}

// AccountByEmail liefert das Konto und den Passwort-Hash.
func (s *Store) AccountByEmail(ctx context.Context, email string) (Account, string, error) {
	acc, err := s.accountWhere(ctx, `email = ?`, email)
	if err != nil {
		return Account{}, "", err
	}
	var hash string
	if err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM accounts WHERE id = ?`, acc.ID).Scan(&hash); err != nil {
		return Account{}, "", err
	}
	return acc, hash, nil
}

// AccountBySession liefert das Konto zu einem noch gültigen Sitzungstoken.
func (s *Store) AccountBySession(ctx context.Context, token string, now time.Time) (Account, error) {
	acc, err := scanAccount(s.db.QueryRowContext(ctx, `
		SELECT `+accountColsA+`
		FROM sessions s
		JOIN accounts a ON a.id = s.account_id
		WHERE s.token = ? AND s.expires_at > ?`, token, millis(now)))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return acc, err
}

// CreateSession speichert ein Sitzungstoken.
func (s *Store) CreateSession(ctx context.Context, accountID, token string, expires time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token, account_id, expires_at) VALUES (?, ?, ?)`,
		token, accountID, millis(expires))
	return err
}

// DeleteSession entfernt ein Sitzungstoken. Ein unbekanntes Token ist kein Fehler.
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token = ?`, token)
	return err
}

// Announce meldet ein ungepaartes oder bekanntes Gerät. Ein fremdes Geheimnis zur selben UUID wird abgelehnt.
func (s *Store) Announce(ctx context.Context, id, secret string, now time.Time) (Device, error) {
	d, err := s.deviceByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		_, insErr := s.db.ExecContext(ctx,
			`INSERT INTO devices (id, secret, last_seen_at, created_at) VALUES (?, ?, ?, ?)`,
			id, secret, millis(now), millis(now))
		if insErr == nil {
			return s.deviceByID(ctx, id)
		}
		if !isUnique(insErr) {
			return Device{}, insErr
		}
		d, err = s.deviceByID(ctx, id)
	}
	if err != nil {
		return Device{}, err
	}
	return s.touch(ctx, d, secret, now)
}

// AuthenticateDevice prüft das Geheimnis und frischt last_seen auf.
func (s *Store) AuthenticateDevice(ctx context.Context, id, secret string, now time.Time) (Device, error) {
	d, err := s.deviceByID(ctx, id)
	if err != nil {
		return Device{}, err
	}
	return s.touch(ctx, d, secret, now)
}

func (s *Store) touch(ctx context.Context, d Device, secret string, now time.Time) (Device, error) {
	if subtle.ConstantTimeCompare([]byte(d.Secret), []byte(secret)) != 1 {
		return Device{}, ErrSecretMismatch
	}
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at = ? WHERE id = ?`, millis(now), d.ID)
	if err != nil {
		return Device{}, err
	}
	d.LastSeen = now.UTC()
	return d, nil
}

// SetSoftware merkt den Stand, der auf dem Gerät läuft, das Modell und den Zeitpunkt.
// Ein leeres Feld bleibt unverändert.
func (s *Store) SetSoftware(ctx context.Context, id, version, board, built string) error {
	sets := make([]string, 0, 3)
	args := make([]any, 0, 4)
	if version != "" {
		sets = append(sets, "software_version = ?")
		args = append(args, version)
	}
	if board != "" {
		sets = append(sets, "board = ?")
		args = append(args, board)
	}
	if built != "" {
		sets = append(sets, "software_built = ?")
		args = append(args, built)
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	return err
}

// SetCard merkt freien und gesamten Platz der Datenpartition und die Zahl der
// Bilder und Videos. Ein nil-Feld bleibt unverändert. Null ist eine gültige Meldung.
func (s *Store) SetCard(ctx context.Context, id string, free, total, images, videos *int64) error {
	sets := make([]string, 0, 4)
	args := make([]any, 0, 5)
	add := func(column string, value *int64) {
		if value == nil {
			return
		}
		sets = append(sets, column+" = ?")
		args = append(args, *value)
	}
	add("disk_free_bytes", free)
	add("disk_total_bytes", total)
	add("image_count", images)
	add("video_count", videos)
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	return err
}

// SetScreenSize merkt die gemeldete Bildgröße. Die Ausrichtung bleibt unberührt.
func (s *Store) SetScreenSize(ctx context.Context, id string, width, height int) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE devices SET screen_width = ?, screen_height = ? WHERE id = ?`,
		width, height, id)
	return err
}

// UnpairedSince liefert Geräte ohne Account, die seit since gesehen wurden.
func (s *Store) UnpairedSince(ctx context.Context, since time.Time) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+deviceCols+`
		FROM devices
		WHERE account_id IS NULL AND last_seen_at >= ?`, millis(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Pair hängt ein noch ungepaartes Gerät an den Account und seine Gruppe.
// Hat das Gerät noch keinen Standort, übernimmt es den Vorschlag der Gruppe, sonst den des Kontos.
func (s *Store) Pair(ctx context.Context, deviceID, accountID, groupID string, now time.Time) (Device, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Device{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
		UPDATE devices
		SET account_id = ?, group_id = ?, paired_at = ?, last_seen_at = ?
		WHERE id = ? AND account_id IS NULL`,
		accountID, groupID, millis(now), millis(now), deviceID)
	if err != nil {
		return Device{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Device{}, err
	}
	if n == 0 {
		return Device{}, ErrGone
	}
	if err := copySuggestion(ctx, tx, deviceID, accountID, groupID); err != nil {
		return Device{}, err
	}
	if err := tx.Commit(); err != nil {
		return Device{}, err
	}
	return s.deviceByID(ctx, deviceID)
}

// Devices listet die gekoppelten Geräte des Accounts, benannte zuerst.
func (s *Store) Devices(ctx context.Context, accountID string) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+deviceCols+`
		FROM devices
		WHERE account_id = ?
		ORDER BY (name = ''), name COLLATE NOCASE, created_at, id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Groups listet die Gruppen des Accounts, älteste zuerst.
func (s *Store) Groups(ctx context.Context, accountID string) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, account_id, name, created_at, address, latitude, longitude, timezone
		FROM device_groups
		WHERE account_id = ?
		ORDER BY created_at, id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DefaultGroup ist die zuerst angelegte Gruppe des Accounts.
func (s *Store) DefaultGroup(ctx context.Context, accountID string) (Group, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, account_id, name, created_at, address, latitude, longitude, timezone
		FROM device_groups
		WHERE account_id = ?
		ORDER BY created_at, id
		LIMIT 1`, accountID)
	g, err := scanGroup(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	return g, err
}

// CreateGroup legt eine weitere Gruppe an.
func (s *Store) CreateGroup(ctx context.Context, accountID, name string, now time.Time) (Group, error) {
	g := Group{ID: newID(), AccountID: accountID, Name: name, CreatedAt: now.UTC()}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO device_groups (id, account_id, name, created_at) VALUES (?, ?, ?, ?)`,
		g.ID, g.AccountID, g.Name, millis(g.CreatedAt))
	if err != nil {
		return Group{}, err
	}
	if _, err := ensureStanding(ctx, s.db, g.ID, g.CreatedAt); err != nil {
		return Group{}, err
	}
	return g, nil
}

// AssignGroup setzt die Gruppe eines gekoppelten Geräts desselben Accounts.
func (s *Store) AssignGroup(ctx context.Context, accountID, deviceID, groupID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var devAccount sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT account_id FROM devices WHERE id = ?`, deviceID).Scan(&devAccount)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !devAccount.Valid || devAccount.String != accountID {
		return ErrNotFound
	}
	var groupAccount string
	err = tx.QueryRowContext(ctx, `SELECT account_id FROM device_groups WHERE id = ?`, groupID).Scan(&groupAccount)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if groupAccount != accountID {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE devices SET group_id = ? WHERE id = ?`, groupID, deviceID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetDeviceName setzt die Bezeichnung eines gekoppelten Geräts. Ein leerer Name löscht sie.
// Derselbe Name, unabhängig von Großschreibung, darf pro Konto nur einmal vorkommen.
func (s *Store) SetDeviceName(ctx context.Context, accountID, deviceID, name string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := deviceOnAccount(ctx, tx, accountID, deviceID); err != nil {
		return err
	}
	if err := nameTaken(ctx, tx, accountID, name, deviceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE devices SET name = ? WHERE id = ? AND account_id = ?`, name, deviceID, accountID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetDeviceMargin setzt Hintergrund, Text und QR eines Displays.
func (s *Store) SetDeviceMargin(ctx context.Context, accountID, deviceID, mode, text, rawURL, color string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE devices SET margin_mode = ?, margin_text = ?, margin_url = ?, margin_color = ?
		WHERE id = ? AND account_id = ?`, mode, text, rawURL, color, deviceID, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// SetDeviceLogUpload schaltet den automatischen Log-Upload eines Geräts.
func (s *Store) SetDeviceLogUpload(ctx context.Context, accountID, deviceID string, on bool) error {
	flag := 0
	if on {
		flag = 1
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE devices SET log_upload = ? WHERE id = ? AND account_id = ?`, flag, deviceID, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// SaveDeviceLog legt einen Log-Ausschnitt ab und behält nur die jüngsten Einträge.
func (s *Store) SaveDeviceLog(ctx context.Context, deviceID, reason, body string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO device_logs (id, device_id, created_at, reason, body) VALUES (?, ?, ?, ?, ?)`,
		newID(), deviceID, millis(now), reason, body); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM device_logs
		WHERE device_id = ? AND id NOT IN (
			SELECT id FROM (
				SELECT id FROM device_logs WHERE device_id = ? ORDER BY created_at DESC, id DESC LIMIT ?
			)
		)`, deviceID, deviceID, domain.KeepDeviceLogs); err != nil {
		return err
	}
	return tx.Commit()
}

// LatestDeviceLog ist der jüngste Log-Ausschnitt des Geräts.
func (s *Store) LatestDeviceLog(ctx context.Context, deviceID string) (DeviceLog, error) {
	var log DeviceLog
	var created int64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, device_id, created_at, reason, body
		FROM device_logs
		WHERE device_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, deviceID).Scan(&log.ID, &log.DeviceID, &created, &log.Reason, &log.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return DeviceLog{}, ErrNotFound
	}
	if err != nil {
		return DeviceLog{}, err
	}
	log.CreatedAt = fromMillis(created)
	return log, nil
}

// DeleteCustomer entfernt ein Kundenkonto mit Geräten, Bildern, Schleifen und Sitzungen.
// Ein Administratorkonto bleibt. Die Bilddateien löscht der Aufrufer danach aus dem Kundenordner.
func (s *Store) DeleteCustomer(ctx context.Context, accountID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var role string
	err = tx.QueryRowContext(ctx, `SELECT role FROM accounts WHERE id = ?`, accountID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && role != RoleCustomer) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	groups := `SELECT id FROM device_groups WHERE account_id = ?`
	steps := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM loop_items WHERE group_id IN (` + groups + `)`, []any{accountID}},
		{`DELETE FROM plans WHERE group_id IN (` + groups + `)`, []any{accountID}},
		{`DELETE FROM playlists WHERE group_id IN (` + groups + `)`, []any{accountID}},
		{`DELETE FROM devices WHERE account_id = ? OR group_id IN (` + groups + `)`, []any{accountID, accountID}},
		{`DELETE FROM media WHERE account_id = ?`, []any{accountID}},
		{`DELETE FROM device_groups WHERE account_id = ?`, []any{accountID}},
		{`DELETE FROM sessions WHERE account_id = ?`, []any{accountID}},
		{`DELETE FROM email_confirmations WHERE account_id = ?`, []any{accountID}},
	}
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step.query, step.args...); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE id = ? AND role = ?`, accountID, RoleCustomer)
	if err != nil {
		return err
	}
	if err := oneRow(res); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteDevice nimmt ein gekoppeltes Gerät vom Konto. Meldet sich der Pi wieder, ist er ungepaart.
func (s *Store) DeleteDevice(ctx context.Context, accountID, deviceID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ? AND account_id = ?`, deviceID, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// AdoptDevice gibt dem Gerät Namen, Gruppe, Standort, Ausrichtung und Randwahl eines anderen Geräts desselben Kontos.
// Der bisherige Pi wird entfernt. Kennung, Geheimnis und Bildschirm des neuen Pis bleiben.
func (s *Store) AdoptDevice(ctx context.Context, accountID, deviceID, fromID string) (Device, error) {
	if deviceID == fromID {
		return Device{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Device{}, err
	}
	defer tx.Rollback()
	if _, err := deviceOnAccount(ctx, tx, accountID, deviceID); err != nil {
		return Device{}, err
	}
	source, err := deviceOnAccount(ctx, tx, accountID, fromID)
	if err != nil {
		return Device{}, err
	}
	if source.Name == "" {
		return Device{}, ErrUnnamed
	}
	if err := nameTaken(ctx, tx, accountID, source.Name, deviceID, fromID); err != nil {
		return Device{}, err
	}
	var groupID, edge, address, timezone any
	var latitude, longitude any
	if source.GroupID != "" {
		groupID = source.GroupID
	}
	if source.BottomEdge != "" {
		edge = source.BottomEdge
	}
	if source.Place.Set {
		address = source.Place.Address
		latitude = source.Place.Latitude
		longitude = source.Place.Longitude
		timezone = source.Place.Timezone
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE devices
		SET name = ?, group_id = ?, orientation = ?, bottom_edge = ?,
		    address = ?, latitude = ?, longitude = ?, timezone = ?,
		    margin_mode = ?, margin_text = ?, margin_url = ?, margin_color = ?, log_upload = ?
		WHERE id = ? AND account_id = ?`,
		source.Name, groupID, source.Orientation, edge,
		address, latitude, longitude, timezone,
		source.MarginMode, source.MarginText, source.MarginURL, source.MarginColor, boolInt(source.LogUpload), deviceID, accountID); err != nil {
		return Device{}, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM devices WHERE id = ? AND account_id = ?`, fromID, accountID)
	if err != nil {
		return Device{}, err
	}
	if err := oneRow(res); err != nil {
		return Device{}, err
	}
	if err := tx.Commit(); err != nil {
		return Device{}, err
	}
	return s.deviceByID(ctx, deviceID)
}

func deviceOnAccount(ctx context.Context, tx *sql.Tx, accountID, deviceID string) (Device, error) {
	d, err := scanDevice(tx.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ? AND account_id = ?`, deviceID, accountID))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	return d, err
}

// nameTaken meldet ErrNameTaken, wenn ein anderes Gerät des Kontos den Namen schon trägt.
func nameTaken(ctx context.Context, tx *sql.Tx, accountID, name string, except ...string) error {
	if name == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, name FROM devices WHERE account_id = ? AND name <> ''`, accountID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, existing string
		if err := rows.Scan(&id, &existing); err != nil {
			return err
		}
		if skipped(id, except) {
			continue
		}
		if strings.EqualFold(existing, name) {
			return ErrNameTaken
		}
	}
	return rows.Err()
}

func skipped(id string, except []string) bool {
	for _, other := range except {
		if id == other {
			return true
		}
	}
	return false
}

// InsertMedia speichert die Metadaten. Die Dateien schreibt der Aufrufer vorher.
func (s *Store) InsertMedia(ctx context.Context, m Media) error {
	var portrait any
	if m.PortraitPath != "" {
		portrait = m.PortraitPath
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO media (
			id, account_id, original_name, format, landscape_path, portrait_path,
			source_width, source_height, duration_ms, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.AccountID, m.OriginalName, m.Format, m.LandscapePath, portrait,
		m.SourceWidth, m.SourceHeight, m.DurationMs, millis(m.CreatedAt))
	return err
}

// Media lädt ein Bild über seine ID.
func (s *Store) Media(ctx context.Context, id string) (Media, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, account_id, original_name, format, landscape_path, portrait_path,
		       source_width, source_height, duration_ms, created_at
		FROM media WHERE id = ?`, id)
	return scanMedia(row)
}

// MediaByAccount listet die Bilder des Accounts, neueste zuerst.
func (s *Store) MediaByAccount(ctx context.Context, accountID string) ([]Media, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, account_id, original_name, format, landscape_path, portrait_path,
		       source_width, source_height, duration_ms, created_at
		FROM media
		WHERE account_id = ?
		ORDER BY created_at DESC, id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Media
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ReplaceLoop ersetzt die Standard-Schleife einer Gruppe. Fenster-Schleifen bleiben.
func (s *Store) ReplaceLoop(ctx context.Context, accountID, groupID string, items []LoopDraft) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ownGroup(ctx, tx, accountID, groupID); err != nil {
		return err
	}
	if _, err := ensureDefaultPlaylist(ctx, tx, groupID, time.Now()); err != nil {
		return err
	}
	if err := replaceStandard(ctx, tx, accountID, groupID, items); err != nil {
		return err
	}
	return tx.Commit()
}

// Loop liest die Standard-Schleife einer Gruppe. Das ist die Vorgabe des Wochenplans.
func (s *Store) Loop(ctx context.Context, groupID string) ([]LoopRow, error) {
	var playlistID sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT playlist_id FROM plans WHERE group_id = ? AND start_date IS NULL`, groupID).Scan(&playlistID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if playlistID.Valid && playlistID.String != "" {
		return loadPlaylist(ctx, s.db, playlistID.String)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT li.position, li.media_id, li.duration_seconds, m.portrait_path, m.duration_ms, m.source_width, m.source_height
		FROM loop_items li
		JOIN media m ON m.id = li.media_id
		WHERE li.group_id = ? AND li.plan_id IS NULL AND li.weekday IS NULL AND li.window_id IS NULL AND li.playlist_id IS NULL
		ORDER BY li.position`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLoopRows(rows)
}

func scanLoopRows(rows *sql.Rows) ([]LoopRow, error) {
	var out []LoopRow
	for rows.Next() {
		var row LoopRow
		var portrait sql.NullString
		if err := rows.Scan(&row.Position, &row.MediaID, &row.DurationSeconds, &portrait, &row.DurationMs, &row.SourceWidth, &row.SourceHeight); err != nil {
			return nil, err
		}
		row.HasPortrait = portrait.Valid && portrait.String != ""
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) deviceByID(ctx context.Context, id string) (Device, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ?`, id)
	d, err := scanDevice(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	return d, err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanAccount(sc scanner) (Account, error) {
	var acc Account
	var created int64
	var address, timezone sql.NullString
	var latitude, longitude sql.NullFloat64
	var confirmed int
	err := sc.Scan(&acc.ID, &acc.Email, &acc.Name, &acc.Title, &acc.Role, &created, &address, &latitude, &longitude, &timezone, &confirmed)
	if err != nil {
		return Account{}, err
	}
	acc.CreatedAt = fromMillis(created)
	acc.Place = readPlace(address, latitude, longitude, timezone)
	acc.EmailConfirmed = confirmed == 1
	if acc.Role == "" {
		acc.Role = RoleCustomer
	}
	return acc, nil
}

func scanDevice(sc scanner) (Device, error) {
	var d Device
	var account, group, bottom, address, timezone sql.NullString
	var latitude, longitude sql.NullFloat64
	var last, created int64
	var paired sql.NullInt64
	var screenWidth, screenHeight sql.NullInt64
	var diskFree, diskTotal, imageCount, videoCount sql.NullInt64
	var logUpload int
	err := sc.Scan(&d.ID, &d.Secret, &account, &group, &last, &paired, &created,
		&d.Orientation, &bottom, &address, &latitude, &longitude, &timezone,
		&screenWidth, &screenHeight, &d.SoftwareVersion, &d.Board, &d.SoftwareBuilt, &d.Name,
		&diskFree, &diskTotal, &imageCount, &videoCount, &d.MarginMode, &d.MarginText, &d.MarginURL, &d.MarginColor,
		&logUpload)
	if err != nil {
		return Device{}, err
	}
	d.AccountID = account.String
	d.GroupID = group.String
	d.BottomEdge = bottom.String
	d.Place = readPlace(address, latitude, longitude, timezone)
	d.LastSeen = fromMillis(last)
	d.CreatedAt = fromMillis(created)
	if paired.Valid {
		d.HasPair = true
		d.PairedAt = fromMillis(paired.Int64)
	}
	if d.Orientation == "" {
		d.Orientation = "landscape"
	}
	if d.MarginMode == "" {
		d.MarginMode = "off"
	}
	if d.MarginColor == "" {
		d.MarginColor = "#000000"
	}
	if screenWidth.Valid {
		d.ScreenWidth = int(screenWidth.Int64)
	}
	if screenHeight.Valid {
		d.ScreenHeight = int(screenHeight.Int64)
	}
	d.DiskFree = int64Ptr(diskFree)
	d.DiskTotal = int64Ptr(diskTotal)
	d.ImageCount = int64Ptr(imageCount)
	d.VideoCount = int64Ptr(videoCount)
	d.LogUpload = logUpload != 0
	return d, nil
}

func int64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func scanGroup(sc scanner) (Group, error) {
	var g Group
	var created int64
	var address, timezone sql.NullString
	var latitude, longitude sql.NullFloat64
	err := sc.Scan(&g.ID, &g.AccountID, &g.Name, &created, &address, &latitude, &longitude, &timezone)
	if err != nil {
		return Group{}, err
	}
	g.CreatedAt = fromMillis(created)
	g.Place = readPlace(address, latitude, longitude, timezone)
	return g, nil
}

func readPlace(address sql.NullString, latitude, longitude sql.NullFloat64, timezone sql.NullString) place.Place {
	if !address.Valid || !latitude.Valid || !longitude.Valid || !timezone.Valid {
		return place.Place{}
	}
	if address.String == "" || timezone.String == "" {
		return place.Place{}
	}
	return place.Place{
		Address:   address.String,
		Latitude:  latitude.Float64,
		Longitude: longitude.Float64,
		Timezone:  timezone.String,
		Set:       true,
	}
}

func scanMedia(sc scanner) (Media, error) {
	var m Media
	var portrait sql.NullString
	var created int64
	err := sc.Scan(&m.ID, &m.AccountID, &m.OriginalName, &m.Format, &m.LandscapePath, &portrait,
		&m.SourceWidth, &m.SourceHeight, &m.DurationMs, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Media{}, ErrNotFound
	}
	if err != nil {
		return Media{}, err
	}
	m.PortraitPath = portrait.String
	m.CreatedAt = fromMillis(created)
	return m, nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE")
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func millis(t time.Time) int64 { return t.UTC().UnixMilli() }

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
