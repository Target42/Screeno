package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"screeno/server/internal/domain"
	"screeno/server/internal/schedule"
)

// Window ist ein Zeitfenster einer Gruppe. Weekdays: Bit 0 ist Montag, Bit 6 ist Sonntag.
type Window struct {
	ID          string
	GroupID     string
	Name        string
	Weekdays    int
	StartMinute int
	EndMinute   int
	CreatedAt   time.Time
}

type rowQuery interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Windows liefert die Zeitfenster der Gruppe, nach Beginn sortiert.
func (s *Store) Windows(ctx context.Context, accountID, groupID string) ([]Window, error) {
	if err := ownGroup(ctx, s.db, accountID, groupID); err != nil {
		return nil, err
	}
	return loadWindows(ctx, s.db, groupID)
}

// WindowLoops liefert die Schleifen aller Fenster der Gruppe.
func (s *Store) WindowLoops(ctx context.Context, accountID, groupID string) (map[string][]LoopRow, error) {
	if err := ownGroup(ctx, s.db, accountID, groupID); err != nil {
		return nil, err
	}
	return loadWindowLoops(ctx, s.db, groupID)
}

// LoopForWindow liest die Schleife eines Fensters.
func (s *Store) LoopForWindow(ctx context.Context, windowID string) ([]LoopRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT li.position, li.media_id, li.duration_seconds, m.portrait_path
		FROM loop_items li
		JOIN media m ON m.id = li.media_id
		WHERE li.window_id = ?
		ORDER BY li.position`, windowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLoopRows(rows)
}

// CreateWindow legt ein Fenster und seine Schleife an.
func (s *Store) CreateWindow(ctx context.Context, accountID string, w Window, items []LoopDraft) (Window, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Window{}, err
	}
	defer tx.Rollback()
	if err := ownGroup(ctx, tx, accountID, w.GroupID); err != nil {
		return Window{}, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM windows WHERE group_id = ?`, w.GroupID).Scan(&n); err != nil {
		return Window{}, err
	}
	if n >= domain.MaxWindows {
		return Window{}, ErrTooMany
	}
	existing, err := loadWindows(ctx, tx, w.GroupID)
	if err != nil {
		return Window{}, err
	}
	w.ID = newID()
	w.CreatedAt = time.Now().UTC()
	if windowsOverlap(existing, w) {
		return Window{}, ErrOverlap
	}
	if err := insertWindow(ctx, tx, w); err != nil {
		return Window{}, err
	}
	if err := replaceItems(ctx, tx, accountID, w.GroupID, w.ID, items); err != nil {
		return Window{}, err
	}
	if err := tx.Commit(); err != nil {
		return Window{}, err
	}
	return w, nil
}

// UpdateWindow ersetzt Zeiten und Schleife eines Fensters.
func (s *Store) UpdateWindow(ctx context.Context, accountID string, w Window, items []LoopDraft) (Window, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Window{}, err
	}
	defer tx.Rollback()
	current, err := lockedWindow(ctx, tx, accountID, w.GroupID, w.ID)
	if err != nil {
		return Window{}, err
	}
	existing, err := loadWindows(ctx, tx, w.GroupID)
	if err != nil {
		return Window{}, err
	}
	w.CreatedAt = current.CreatedAt
	if windowsOverlap(existing, w) {
		return Window{}, ErrOverlap
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE windows
		SET name = ?, weekdays = ?, start_minute = ?, end_minute = ?
		WHERE id = ? AND group_id = ?`,
		w.Name, w.Weekdays, w.StartMinute, w.EndMinute, w.ID, w.GroupID)
	if err != nil {
		return Window{}, err
	}
	if err := replaceItems(ctx, tx, accountID, w.GroupID, w.ID, items); err != nil {
		return Window{}, err
	}
	if err := tx.Commit(); err != nil {
		return Window{}, err
	}
	return w, nil
}

// DeleteWindow entfernt das Fenster und seine Schleife.
func (s *Store) DeleteWindow(ctx context.Context, accountID, groupID, windowID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := lockedWindow(ctx, tx, accountID, groupID, windowID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM loop_items WHERE window_id = ?`, windowID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM windows WHERE id = ? AND group_id = ?`, windowID, groupID); err != nil {
		return err
	}
	return tx.Commit()
}

func ownGroup(ctx context.Context, q rowQuery, accountID, groupID string) error {
	var owner string
	err := q.QueryRowContext(ctx, `SELECT account_id FROM device_groups WHERE id = ?`, groupID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner != accountID {
		return ErrNotFound
	}
	return nil
}

func lockedWindow(ctx context.Context, q rowQuery, accountID, groupID, windowID string) (Window, error) {
	row := q.QueryRowContext(ctx, `
		SELECT w.id, w.group_id, w.name, w.weekdays, w.start_minute, w.end_minute, w.created_at
		FROM windows w
		JOIN device_groups g ON g.id = w.group_id
		WHERE w.id = ? AND w.group_id = ? AND g.account_id = ?`, windowID, groupID, accountID)
	return scanWindow(row)
}

func loadWindows(ctx context.Context, q rowQuery, groupID string) ([]Window, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, group_id, name, weekdays, start_minute, end_minute, created_at
		FROM windows
		WHERE group_id = ?
		ORDER BY start_minute, id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Window
	for rows.Next() {
		w, err := scanWindow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func loadWindowLoops(ctx context.Context, q rowQuery, groupID string) (map[string][]LoopRow, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT li.window_id, li.position, li.media_id, li.duration_seconds, m.portrait_path
		FROM loop_items li
		JOIN media m ON m.id = li.media_id
		WHERE li.group_id = ? AND li.window_id IS NOT NULL
		ORDER BY li.window_id, li.position`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]LoopRow{}
	for rows.Next() {
		var windowID string
		var row LoopRow
		var portrait sql.NullString
		if err := rows.Scan(&windowID, &row.Position, &row.MediaID, &row.DurationSeconds, &portrait); err != nil {
			return nil, err
		}
		row.HasPortrait = portrait.Valid && portrait.String != ""
		out[windowID] = append(out[windowID], row)
	}
	return out, rows.Err()
}

func insertWindow(ctx context.Context, q rowQuery, w Window) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO windows (id, group_id, name, weekdays, start_minute, end_minute, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.GroupID, w.Name, w.Weekdays, w.StartMinute, w.EndMinute, millis(w.CreatedAt))
	return err
}

func replaceItems(ctx context.Context, q rowQuery, accountID, groupID, windowID string, items []LoopDraft) error {
	if err := validateMediaOwners(ctx, q, accountID, items); err != nil {
		return err
	}
	var err error
	if windowID == "" {
		_, err = q.ExecContext(ctx, `DELETE FROM loop_items WHERE group_id = ? AND window_id IS NULL`, groupID)
	} else {
		_, err = q.ExecContext(ctx, `DELETE FROM loop_items WHERE window_id = ?`, windowID)
	}
	if err != nil {
		return err
	}
	for i, item := range items {
		var wid any
		if windowID != "" {
			wid = windowID
		}
		if _, err := q.ExecContext(ctx, `
			INSERT INTO loop_items (id, group_id, window_id, position, media_id, duration_seconds)
			VALUES (?, ?, ?, ?, ?, ?)`,
			newID(), groupID, wid, i, item.MediaID, item.DurationSeconds); err != nil {
			return err
		}
	}
	return nil
}

func validateMediaOwners(ctx context.Context, q rowQuery, accountID string, items []LoopDraft) error {
	for _, item := range items {
		var owner string
		err := q.QueryRowContext(ctx, `SELECT account_id FROM media WHERE id = ?`, item.MediaID).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != accountID) {
			return ErrMediaOwner
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func windowsOverlap(existing []Window, candidate Window) bool {
	next := scheduleWindow(candidate)
	for _, w := range existing {
		if w.ID == candidate.ID {
			continue
		}
		if schedule.Overlaps(scheduleWindow(w), next) {
			return true
		}
	}
	return false
}

func scheduleWindow(w Window) schedule.Window {
	return schedule.Window{
		ID:          w.ID,
		Weekdays:    uint8(w.Weekdays & 0x7f),
		StartMinute: w.StartMinute,
		EndMinute:   w.EndMinute,
	}
}

func scanWindow(sc scanner) (Window, error) {
	var w Window
	var created int64
	err := sc.Scan(&w.ID, &w.GroupID, &w.Name, &w.Weekdays, &w.StartMinute, &w.EndMinute, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Window{}, ErrNotFound
	}
	if err != nil {
		return Window{}, err
	}
	w.CreatedAt = fromMillis(created)
	return w, nil
}
