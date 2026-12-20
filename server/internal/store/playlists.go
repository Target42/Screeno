package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"screeno/server/internal/domain"
)

const standardPlaylistName = "Standard"

var migrateWeekdayNames = []string{"Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag", "Sonntag"}

// Playlist ist eine benannte Schleife. Tage und Uhrzeiten verweisen nur auf den Namen.
type Playlist struct {
	ID        string
	GroupID   string
	Name      string
	CreatedAt time.Time
}

// CreatePlaylist legt eine leere Schleife an.
func (s *Store) CreatePlaylist(ctx context.Context, accountID, groupID, name string) (Playlist, error) {
	name, err := cleanPlaylistName(name)
	if err != nil {
		return Playlist{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Playlist{}, err
	}
	defer tx.Rollback()
	if err := ownGroup(ctx, tx, accountID, groupID); err != nil {
		return Playlist{}, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM playlists WHERE group_id = ?`, groupID).Scan(&n); err != nil {
		return Playlist{}, err
	}
	if n >= domain.MaxPlaylists {
		return Playlist{}, ErrTooManyPlaylists
	}
	if err := playlistNameTaken(ctx, tx, groupID, name, ""); err != nil {
		return Playlist{}, err
	}
	pl := Playlist{ID: newID(), GroupID: groupID, Name: name, CreatedAt: time.Now().UTC()}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO playlists (id, group_id, name, created_at) VALUES (?, ?, ?, ?)`,
		pl.ID, pl.GroupID, pl.Name, millis(pl.CreatedAt)); err != nil {
		return Playlist{}, err
	}
	if err := tx.Commit(); err != nil {
		return Playlist{}, err
	}
	return pl, nil
}

// RenamePlaylist ändert den Namen. Die Zuweisungen der Tage bleiben.
func (s *Store) RenamePlaylist(ctx context.Context, accountID, groupID, playlistID, name string) error {
	name, err := cleanPlaylistName(name)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pl, err := lockedPlaylist(ctx, tx, accountID, playlistID)
	if err != nil {
		return err
	}
	if pl.GroupID != groupID {
		return ErrNotFound
	}
	if err := playlistNameTaken(ctx, tx, groupID, name, pl.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE playlists SET name = ? WHERE id = ?`, name, pl.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeletePlaylist entfernt die Schleife. Tage, die sie spielen, fallen auf die Vorgabe zurück.
// Die Vorgabe eines Plans bleibt.
func (s *Store) DeletePlaylist(ctx context.Context, accountID, groupID, playlistID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pl, err := lockedPlaylist(ctx, tx, accountID, playlistID)
	if err != nil {
		return err
	}
	if pl.GroupID != groupID {
		return ErrNotFound
	}
	var kept int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM plans WHERE playlist_id = ?`, pl.ID).Scan(&kept); err != nil {
		return err
	}
	if kept > 0 {
		return ErrPlaylistKept
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM plan_windows
		WHERE EXISTS (
			SELECT 1 FROM plan_days d
			WHERE d.plan_id = plan_windows.plan_id AND d.weekday = plan_windows.weekday AND d.playlist_id = ?
		)`, pl.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM plan_days WHERE playlist_id = ?`, pl.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM plan_windows WHERE playlist_id = ?`, pl.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM loop_items WHERE playlist_id = ?`, pl.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM playlists WHERE id = ?`, pl.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplacePlaylist ersetzt die Bilder einer Schleife.
func (s *Store) ReplacePlaylist(ctx context.Context, accountID, playlistID string, items []LoopDraft) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pl, err := lockedPlaylist(ctx, tx, accountID, playlistID)
	if err != nil {
		return err
	}
	if err := replacePlaylist(ctx, tx, accountID, pl.GroupID, pl.ID, items); err != nil {
		return err
	}
	return tx.Commit()
}

// SetDayPlaylist lässt den Wochentag eine benannte Schleife spielen.
func (s *Store) SetDayPlaylist(ctx context.Context, accountID, planID string, weekday int, playlistID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan, err := lockedPlan(ctx, tx, accountID, planID)
	if err != nil {
		return err
	}
	if err := setDayPlaylist(ctx, tx, plan, weekday, playlistID); err != nil {
		return err
	}
	return tx.Commit()
}

func setDayPlaylist(ctx context.Context, q rowQuery, plan Plan, weekday int, playlistID string) error {
	if weekday < 0 || weekday > 6 {
		return ErrDay
	}
	if err := ownPlaylist(ctx, q, plan.GroupID, playlistID); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `
		DELETE FROM loop_items WHERE plan_id = ? AND weekday = ? AND window_id IS NULL`,
		plan.ID, weekday); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `
		INSERT INTO plan_days (plan_id, weekday, mode, playlist_id) VALUES (?, ?, 'own', ?)
		ON CONFLICT (plan_id, weekday) DO UPDATE SET mode = 'own', playlist_id = excluded.playlist_id`,
		plan.ID, weekday, playlistID)
	return err
}

func ensureDefaultPlaylist(ctx context.Context, q rowQuery, groupID string, now time.Time) (string, error) {
	if _, err := ensureStanding(ctx, q, groupID, now); err != nil {
		return "", err
	}
	var planID string
	var playlistID sql.NullString
	err := q.QueryRowContext(ctx, `
		SELECT id, playlist_id FROM plans WHERE group_id = ? AND start_date IS NULL`, groupID).Scan(&planID, &playlistID)
	if err != nil {
		return "", err
	}
	if playlistID.Valid && playlistID.String != "" {
		return playlistID.String, nil
	}
	id := newID()
	if _, err := q.ExecContext(ctx, `
		INSERT INTO playlists (id, group_id, name, created_at) VALUES (?, ?, ?, ?)`,
		id, groupID, standardPlaylistName, millis(now)); err != nil {
		return "", err
	}
	if _, err := q.ExecContext(ctx, `UPDATE plans SET playlist_id = ? WHERE id = ?`, id, planID); err != nil {
		return "", err
	}
	if _, err := q.ExecContext(ctx, `
		UPDATE loop_items SET playlist_id = ?
		WHERE group_id = ? AND plan_id IS NULL AND weekday IS NULL AND window_id IS NULL AND playlist_id IS NULL`,
		id, groupID); err != nil {
		return "", err
	}
	return id, nil
}

func replacePlaylist(ctx context.Context, q rowQuery, accountID, groupID, playlistID string, items []LoopDraft) error {
	if err := ownPlaylist(ctx, q, groupID, playlistID); err != nil {
		return err
	}
	if err := validateMediaOwners(ctx, q, accountID, items); err != nil {
		return err
	}
	if err := pinVideoDuration(ctx, q, items); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM loop_items WHERE playlist_id = ?`, playlistID); err != nil {
		return err
	}
	for i, item := range items {
		if _, err := q.ExecContext(ctx, `
			INSERT INTO loop_items (id, group_id, playlist_id, position, media_id, duration_seconds)
			VALUES (?, ?, ?, ?, ?, ?)`,
			newID(), groupID, playlistID, i, item.MediaID, item.DurationSeconds); err != nil {
			return err
		}
	}
	return nil
}

func loadPlaylist(ctx context.Context, q rowQuery, playlistID string) ([]LoopRow, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT li.position, li.media_id, li.duration_seconds, m.portrait_path, m.duration_ms, m.source_width, m.source_height
		FROM loop_items li
		JOIN media m ON m.id = li.media_id
		WHERE li.playlist_id = ?
		ORDER BY li.position`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLoopRows(rows)
}

func loadPlaylistLoops(ctx context.Context, q rowQuery, groupID string, out *Schedule) error {
	rows, err := q.QueryContext(ctx, `
		SELECT id, group_id, name, created_at
		FROM playlists
		WHERE group_id = ?
		ORDER BY created_at, id`, groupID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		pl, err := scanPlaylist(rows)
		if err != nil {
			return err
		}
		out.Playlists = append(out.Playlists, pl)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	itemRows, err := q.QueryContext(ctx, `
		SELECT li.playlist_id, li.position, li.media_id, li.duration_seconds, m.portrait_path, m.duration_ms, m.source_width, m.source_height
		FROM loop_items li
		JOIN media m ON m.id = li.media_id
		WHERE li.group_id = ? AND li.playlist_id IS NOT NULL
		ORDER BY li.position`, groupID)
	if err != nil {
		return err
	}
	defer itemRows.Close()
	for itemRows.Next() {
		var playlistID string
		var row LoopRow
		var portrait sql.NullString
		if err := itemRows.Scan(&playlistID, &row.Position, &row.MediaID, &row.DurationSeconds, &portrait, &row.DurationMs, &row.SourceWidth, &row.SourceHeight); err != nil {
			return err
		}
		row.HasPortrait = portrait.Valid && portrait.String != ""
		out.PlaylistLoops[playlistID] = append(out.PlaylistLoops[playlistID], row)
	}
	return itemRows.Err()
}

func applyPlaylists(out *Schedule) {
	if out.Standing.PlaylistID != "" {
		out.Standard = out.PlaylistLoops[out.Standing.PlaylistID]
	}
	for _, period := range out.Periods {
		if period.PlaylistID != "" {
			out.PlanLoops[period.ID] = out.PlaylistLoops[period.PlaylistID]
		}
	}
	for _, day := range out.Days {
		if day.PlaylistID != "" {
			out.DayLoops[DayKey(day.PlanID, day.Weekday)] = out.PlaylistLoops[day.PlaylistID]
		}
	}
	for _, window := range out.Windows {
		if window.PlaylistID != "" {
			out.WindowLoops[window.ID] = out.PlaylistLoops[window.PlaylistID]
		}
	}
}

func ownPlaylist(ctx context.Context, q rowQuery, groupID, playlistID string) error {
	var owner string
	err := q.QueryRowContext(ctx, `SELECT group_id FROM playlists WHERE id = ?`, playlistID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != groupID) {
		return ErrNotFound
	}
	return err
}

func lockedPlaylist(ctx context.Context, q rowQuery, accountID, playlistID string) (Playlist, error) {
	row := q.QueryRowContext(ctx, `
		SELECT p.id, p.group_id, p.name, p.created_at
		FROM playlists p
		JOIN device_groups g ON g.id = p.group_id
		WHERE p.id = ? AND g.account_id = ?`, playlistID, accountID)
	return scanPlaylist(row)
}

func scanPlaylist(sc scanner) (Playlist, error) {
	var pl Playlist
	var created int64
	err := sc.Scan(&pl.ID, &pl.GroupID, &pl.Name, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Playlist{}, ErrNotFound
	}
	if err != nil {
		return Playlist{}, err
	}
	pl.CreatedAt = fromMillis(created)
	return pl, nil
}

func playlistNameTaken(ctx context.Context, q rowQuery, groupID, name, except string) error {
	rows, err := q.QueryContext(ctx, `SELECT id, name FROM playlists WHERE group_id = ?`, groupID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, existing string
		if err := rows.Scan(&id, &existing); err != nil {
			return err
		}
		if id != except && strings.EqualFold(existing, name) {
			return ErrPlaylistName
		}
	}
	return rows.Err()
}

func cleanPlaylistName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return "", ErrPlaylistName
	}
	return name, nil
}

func takePlaylistName(used map[string]struct{}, base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "Schleife"
	}
	if _, ok := used[strings.ToLower(base)]; !ok {
		used[strings.ToLower(base)] = struct{}{}
		return base
	}
	for n := 2; n < 1000; n++ {
		candidate := fmt.Sprintf("%s %d", base, n)
		key := strings.ToLower(candidate)
		if _, ok := used[key]; !ok {
			used[key] = struct{}{}
			return candidate
		}
	}
	return base
}

func nullID(id string) any {
	if id == "" {
		return nil
	}
	return id
}
