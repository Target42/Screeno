package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"screeno/server/internal/domain"
)

// Plan ist der Wochenplan einer Gruppe oder ein Zeitraum.
// Leere Daten heißen: der Plan gilt an jedem Datum.
// PlaylistID ist die Schleife, die ein Tag ohne eigene Angabe spielt.
type Plan struct {
	ID         string
	GroupID    string
	Name       string
	StartDate  string
	EndDate    string
	PlaylistID string
	CreatedAt  time.Time
}

// PlanDay ist die Angabe eines Wochentags. Mode ist own oder previous.
// Bei own nennt PlaylistID die benannte Schleife. Ohne sie bleiben ältere Tagesschleifen gültig.
type PlanDay struct {
	PlanID     string
	Weekday    int
	Mode       string
	PlaylistID string
}

// PlanWindow ist eine Uhrzeit an einem Tag.
// PlaylistID nennt die Schleife. Ohne sie bleibt die ältere Fenster-Schleife gültig.
type PlanWindow struct {
	ID          string
	PlanID      string
	Name        string
	Weekday     int
	StartMinute int
	EndMinute   int
	PlaylistID  string
	CreatedAt   time.Time
}

// Schedule ist der gespeicherte Plan einer Gruppe, noch ohne Auflösung von „Wie Vortag“.
type Schedule struct {
	Standing      Plan
	Periods       []Plan
	Days          []PlanDay
	Windows       []PlanWindow
	Playlists     []Playlist
	Standard      []LoopRow
	PlanLoops     map[string][]LoopRow
	DayLoops      map[string][]LoopRow
	WindowLoops   map[string][]LoopRow
	PlaylistLoops map[string][]LoopRow
}

// DayKey verbindet Plan und Wochentag für die Tagesschleife.
func DayKey(planID string, weekday int) string {
	return planID + ":" + strconv.Itoa(weekday)
}

// Schedule liest den Wochenplan und die Zeiträume der Gruppe.
func (s *Store) Schedule(ctx context.Context, accountID, groupID string) (Schedule, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Schedule{}, err
	}
	defer tx.Rollback()
	if err := ownGroup(ctx, tx, accountID, groupID); err != nil {
		return Schedule{}, err
	}
	if _, err := ensureDefaultPlaylist(ctx, tx, groupID, time.Now()); err != nil {
		return Schedule{}, err
	}
	out, err := loadSchedule(ctx, tx, groupID)
	if err != nil {
		return Schedule{}, err
	}
	if err := tx.Commit(); err != nil {
		return Schedule{}, err
	}
	return out, nil
}

// SetDayMode setzt einen Wochentag auf own, previous oder löscht die Angabe.
// previous und das Löschen nehmen die Uhrzeiten und die Tagesschleife mit.
func (s *Store) SetDayMode(ctx context.Context, accountID, planID string, weekday int, mode string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan, err := lockedPlan(ctx, tx, accountID, planID)
	if err != nil {
		return err
	}
	if err := setDayMode(ctx, tx, plan, weekday, mode); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplaceDayLoop ersetzt die Schleife eines Tages mit eigener Angabe.
func (s *Store) ReplaceDayLoop(ctx context.Context, accountID, planID string, weekday int, items []LoopDraft) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan, err := lockedPlan(ctx, tx, accountID, planID)
	if err != nil {
		return err
	}
	mode, err := dayMode(ctx, tx, plan.ID, weekday)
	if err != nil {
		return err
	}
	if mode != "own" {
		return ErrDay
	}
	if err := replaceOwned(ctx, tx, accountID, loopOwner{
		groupID: plan.GroupID, planID: plan.ID, weekday: weekday, hasDay: true,
	}, items); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplacePlanLoop ersetzt die Standard-Schleife eines Zeitraums.
func (s *Store) ReplacePlanLoop(ctx context.Context, accountID, planID string, items []LoopDraft) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan, err := lockedPlan(ctx, tx, accountID, planID)
	if err != nil {
		return err
	}
	if plan.StartDate == "" {
		return ErrNotFound
	}
	if err := replaceOwned(ctx, tx, accountID, loopOwner{groupID: plan.GroupID, planID: plan.ID}, items); err != nil {
		return err
	}
	return tx.Commit()
}

// CreatePlanWindow legt eine Uhrzeit und ihre Schleife an.
func (s *Store) CreatePlanWindow(ctx context.Context, accountID string, w PlanWindow, items []LoopDraft) (PlanWindow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PlanWindow{}, err
	}
	defer tx.Rollback()
	plan, err := lockedPlan(ctx, tx, accountID, w.PlanID)
	if err != nil {
		return PlanWindow{}, err
	}
	mode, err := dayMode(ctx, tx, plan.ID, w.Weekday)
	if err != nil {
		return PlanWindow{}, err
	}
	switch mode {
	case "own":
	case "":
		if w.PlaylistID == "" || plan.PlaylistID == "" {
			return PlanWindow{}, ErrDay
		}
		if err := setDayPlaylist(ctx, tx, plan, w.Weekday, plan.PlaylistID); err != nil {
			return PlanWindow{}, err
		}
	default:
		return PlanWindow{}, ErrDay
	}
	if w.PlaylistID != "" {
		if err := ownPlaylist(ctx, tx, plan.GroupID, w.PlaylistID); err != nil {
			return PlanWindow{}, err
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM plan_windows WHERE plan_id = ?`, plan.ID).Scan(&n); err != nil {
		return PlanWindow{}, err
	}
	if n >= domain.MaxWindows {
		return PlanWindow{}, ErrTooMany
	}
	existing, err := loadWindows(ctx, tx, plan.ID, w.Weekday)
	if err != nil {
		return PlanWindow{}, err
	}
	w.ID = newID()
	w.CreatedAt = time.Now().UTC()
	if windowOverlaps(existing, w) {
		return PlanWindow{}, ErrOverlap
	}
	if err := insertWindow(ctx, tx, w); err != nil {
		return PlanWindow{}, err
	}
	if w.PlaylistID != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM loop_items WHERE window_id = ?`, w.ID); err != nil {
			return PlanWindow{}, err
		}
	} else if err := replaceOwned(ctx, tx, accountID, loopOwner{groupID: plan.GroupID, windowID: w.ID}, items); err != nil {
		return PlanWindow{}, err
	}
	if err := tx.Commit(); err != nil {
		return PlanWindow{}, err
	}
	return w, nil
}

// UpdatePlanWindow ersetzt Zeiten und Schleife einer Uhrzeit.
func (s *Store) UpdatePlanWindow(ctx context.Context, accountID, groupID string, w PlanWindow, items []LoopDraft) (PlanWindow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PlanWindow{}, err
	}
	defer tx.Rollback()
	current, err := lockedWindow(ctx, tx, accountID, groupID, w.ID)
	if err != nil {
		return PlanWindow{}, err
	}
	existing, err := loadWindows(ctx, tx, current.PlanID, current.Weekday)
	if err != nil {
		return PlanWindow{}, err
	}
	w.PlanID = current.PlanID
	w.Weekday = current.Weekday
	w.CreatedAt = current.CreatedAt
	if windowOverlaps(existing, w) {
		return PlanWindow{}, ErrOverlap
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE plan_windows SET name = ?, start_minute = ?, end_minute = ? WHERE id = ?`,
		w.Name, w.StartMinute, w.EndMinute, w.ID)
	if err != nil {
		return PlanWindow{}, err
	}
	if err := replaceOwned(ctx, tx, accountID, loopOwner{groupID: groupID, windowID: w.ID}, items); err != nil {
		return PlanWindow{}, err
	}
	if err := tx.Commit(); err != nil {
		return PlanWindow{}, err
	}
	return w, nil
}

// DeletePlanWindow entfernt die Uhrzeit und ihre Schleife.
func (s *Store) DeletePlanWindow(ctx context.Context, accountID, groupID, windowID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := lockedWindow(ctx, tx, accountID, groupID, windowID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM plan_windows WHERE id = ?`, windowID); err != nil {
		return err
	}
	return tx.Commit()
}

// CreatePeriod legt einen Zeitraum und seine Standard-Schleife an.
func (s *Store) CreatePeriod(ctx context.Context, accountID string, p Plan, items []LoopDraft) (Plan, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Plan{}, err
	}
	defer tx.Rollback()
	if err := ownGroup(ctx, tx, accountID, p.GroupID); err != nil {
		return Plan{}, err
	}
	if p.StartDate == "" || p.EndDate == "" || p.EndDate < p.StartDate {
		return Plan{}, ErrDate
	}
	if p.PlaylistID != "" {
		if err := ownPlaylist(ctx, tx, p.GroupID, p.PlaylistID); err != nil {
			return Plan{}, err
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM plans WHERE group_id = ? AND start_date IS NOT NULL`, p.GroupID).Scan(&n); err != nil {
		return Plan{}, err
	}
	if n >= domain.MaxPeriods {
		return Plan{}, ErrTooManyPeriods
	}
	p.ID = newID()
	p.CreatedAt = time.Now().UTC()
	if err := insertPlan(ctx, tx, p); err != nil {
		return Plan{}, err
	}
	if err := replaceOwned(ctx, tx, accountID, loopOwner{groupID: p.GroupID, planID: p.ID}, items); err != nil {
		return Plan{}, err
	}
	if err := tx.Commit(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// UpdatePeriod ersetzt Name, Daten und auf Wunsch die Standard-Schleife eines Zeitraums.
func (s *Store) UpdatePeriod(ctx context.Context, accountID string, p Plan, items []LoopDraft, replace bool) (Plan, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Plan{}, err
	}
	defer tx.Rollback()
	current, err := lockedPlan(ctx, tx, accountID, p.ID)
	if err != nil {
		return Plan{}, err
	}
	if current.StartDate == "" || current.GroupID != p.GroupID {
		return Plan{}, ErrNotFound
	}
	if p.StartDate == "" || p.EndDate == "" || p.EndDate < p.StartDate {
		return Plan{}, ErrDate
	}
	p.CreatedAt = current.CreatedAt
	_, err = tx.ExecContext(ctx, `
		UPDATE plans SET name = ?, start_date = ?, end_date = ? WHERE id = ?`,
		p.Name, p.StartDate, p.EndDate, p.ID)
	if err != nil {
		return Plan{}, err
	}
	if p.PlaylistID != "" {
		if err := ownPlaylist(ctx, tx, current.GroupID, p.PlaylistID); err != nil {
			return Plan{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE plans SET playlist_id = ? WHERE id = ?`, p.PlaylistID, p.ID); err != nil {
			return Plan{}, err
		}
	}
	if replace {
		if err := replaceOwned(ctx, tx, accountID, loopOwner{groupID: p.GroupID, planID: p.ID}, items); err != nil {
			return Plan{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// DeletePeriod entfernt einen Zeitraum mit Tagen, Uhrzeiten und Schleifen.
func (s *Store) DeletePeriod(ctx context.Context, accountID, groupID, planID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan, err := lockedPlan(ctx, tx, accountID, planID)
	if err != nil {
		return err
	}
	if plan.GroupID != groupID || plan.StartDate == "" {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM plans WHERE id = ?`, planID); err != nil {
		return err
	}
	return tx.Commit()
}

// LoopForWindow liest die Schleife einer Uhrzeit.
func (s *Store) LoopForWindow(ctx context.Context, windowID string) ([]LoopRow, error) {
	var playlistID sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT playlist_id FROM plan_windows WHERE id = ?`, windowID).Scan(&playlistID)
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
		WHERE li.window_id = ?
		ORDER BY li.position`, windowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLoopRows(rows)
}

func loadSchedule(ctx context.Context, q rowQuery, groupID string) (Schedule, error) {
	out := Schedule{
		PlanLoops:     map[string][]LoopRow{},
		DayLoops:      map[string][]LoopRow{},
		WindowLoops:   map[string][]LoopRow{},
		PlaylistLoops: map[string][]LoopRow{},
	}
	plans, err := loadPlans(ctx, q, groupID)
	if err != nil {
		return Schedule{}, err
	}
	for _, plan := range plans {
		if plan.StartDate == "" {
			out.Standing = plan
			continue
		}
		out.Periods = append(out.Periods, plan)
	}
	if out.Standing.ID == "" {
		return Schedule{}, ErrNotFound
	}
	out.Days, err = loadDays(ctx, q, groupID)
	if err != nil {
		return Schedule{}, err
	}
	out.Windows, err = loadWindows(ctx, q, groupID, -1)
	if err != nil {
		return Schedule{}, err
	}
	out.Standard, err = loadStandard(ctx, q, groupID)
	if err != nil {
		return Schedule{}, err
	}
	if err := loadOwnedLoops(ctx, q, groupID, &out); err != nil {
		return Schedule{}, err
	}
	if err := loadPlaylistLoops(ctx, q, groupID, &out); err != nil {
		return Schedule{}, err
	}
	applyPlaylists(&out)
	return out, nil
}

func setDayMode(ctx context.Context, q rowQuery, plan Plan, weekday int, mode string) error {
	if mode == "" {
		if _, err := q.ExecContext(ctx, `DELETE FROM plan_windows WHERE plan_id = ? AND weekday = ?`, plan.ID, weekday); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `
			DELETE FROM loop_items
			WHERE plan_id = ? AND weekday = ? AND window_id IS NULL`, plan.ID, weekday); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, `DELETE FROM plan_days WHERE plan_id = ? AND weekday = ?`, plan.ID, weekday)
		return err
	}
	if mode == "previous" {
		if _, err := q.ExecContext(ctx, `DELETE FROM plan_windows WHERE plan_id = ? AND weekday = ?`, plan.ID, weekday); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `
			DELETE FROM loop_items
			WHERE plan_id = ? AND weekday = ? AND window_id IS NULL`, plan.ID, weekday); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, `
		INSERT INTO plan_days (plan_id, weekday, mode) VALUES (?, ?, ?)
		ON CONFLICT (plan_id, weekday) DO UPDATE SET mode = excluded.mode, playlist_id = NULL`,
		plan.ID, weekday, mode)
	return err
}

func dayMode(ctx context.Context, q rowQuery, planID string, weekday int) (string, error) {
	var mode string
	err := q.QueryRowContext(ctx, `SELECT mode FROM plan_days WHERE plan_id = ? AND weekday = ?`, planID, weekday).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return mode, err
}

func ensureStanding(ctx context.Context, q rowQuery, groupID string, now time.Time) (string, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT id FROM plans WHERE group_id = ? AND start_date IS NULL`, groupID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	id = newID()
	_, err = q.ExecContext(ctx, `
		INSERT INTO plans (id, group_id, name, start_date, end_date, created_at)
		VALUES (?, ?, '', NULL, NULL, ?)`, id, groupID, millis(now))
	if isUnique(err) {
		err = q.QueryRowContext(ctx, `SELECT id FROM plans WHERE group_id = ? AND start_date IS NULL`, groupID).Scan(&id)
	}
	return id, err
}

func insertPlan(ctx context.Context, q rowQuery, p Plan) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO plans (id, group_id, name, start_date, end_date, created_at, playlist_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.GroupID, p.Name, p.StartDate, p.EndDate, millis(p.CreatedAt), nullID(p.PlaylistID))
	return err
}

func insertWindow(ctx context.Context, q rowQuery, w PlanWindow) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO plan_windows (id, plan_id, weekday, name, start_minute, end_minute, created_at, playlist_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.PlanID, w.Weekday, w.Name, w.StartMinute, w.EndMinute, millis(w.CreatedAt), nullID(w.PlaylistID))
	return err
}

type loopOwner struct {
	groupID  string
	planID   string
	weekday  int
	hasDay   bool
	windowID string
}

func replaceOwned(ctx context.Context, q rowQuery, accountID string, owner loopOwner, items []LoopDraft) error {
	if err := validateMediaOwners(ctx, q, accountID, items); err != nil {
		return err
	}
	if err := pinVideoDuration(ctx, q, items); err != nil {
		return err
	}
	var err error
	switch {
	case owner.windowID != "":
		_, err = q.ExecContext(ctx, `DELETE FROM loop_items WHERE window_id = ?`, owner.windowID)
	case owner.hasDay:
		_, err = q.ExecContext(ctx, `
			DELETE FROM loop_items WHERE plan_id = ? AND weekday = ? AND window_id IS NULL`,
			owner.planID, owner.weekday)
	case owner.planID != "":
		_, err = q.ExecContext(ctx, `
			DELETE FROM loop_items WHERE plan_id = ? AND weekday IS NULL AND window_id IS NULL`,
			owner.planID)
	default:
		_, err = q.ExecContext(ctx, `
			DELETE FROM loop_items
			WHERE group_id = ? AND plan_id IS NULL AND weekday IS NULL AND window_id IS NULL`,
			owner.groupID)
	}
	if err != nil {
		return err
	}
	for i, item := range items {
		var planID, windowID any
		var weekday any
		if owner.planID != "" {
			planID = owner.planID
		}
		if owner.hasDay {
			weekday = owner.weekday
		}
		if owner.windowID != "" {
			windowID = owner.windowID
		}
		if _, err := q.ExecContext(ctx, `
			INSERT INTO loop_items (id, group_id, plan_id, weekday, window_id, position, media_id, duration_seconds)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			newID(), owner.groupID, planID, weekday, windowID, i, item.MediaID, item.DurationSeconds); err != nil {
			return err
		}
	}
	return nil
}

func replaceStandard(ctx context.Context, q rowQuery, accountID, groupID string, items []LoopDraft) error {
	var playlistID sql.NullString
	err := q.QueryRowContext(ctx, `
		SELECT playlist_id FROM plans WHERE group_id = ? AND start_date IS NULL`, groupID).Scan(&playlistID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if playlistID.Valid && playlistID.String != "" {
		return replacePlaylist(ctx, q, accountID, groupID, playlistID.String, items)
	}
	return replaceOwned(ctx, q, accountID, loopOwner{groupID: groupID}, items)
}

func loadPlans(ctx context.Context, q rowQuery, groupID string) ([]Plan, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, group_id, name, start_date, end_date, created_at, playlist_id
		FROM plans
		WHERE group_id = ?
		ORDER BY start_date IS NULL DESC, start_date, id`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Plan
	for rows.Next() {
		plan, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, plan)
	}
	return out, rows.Err()
}

func loadDays(ctx context.Context, q rowQuery, groupID string) ([]PlanDay, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT d.plan_id, d.weekday, d.mode, d.playlist_id
		FROM plan_days d
		JOIN plans p ON p.id = d.plan_id
		WHERE p.group_id = ?
		ORDER BY d.plan_id, d.weekday`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlanDay
	for rows.Next() {
		var day PlanDay
		var playlist sql.NullString
		if err := rows.Scan(&day.PlanID, &day.Weekday, &day.Mode, &playlist); err != nil {
			return nil, err
		}
		day.PlaylistID = playlist.String
		out = append(out, day)
	}
	return out, rows.Err()
}

func loadWindows(ctx context.Context, q rowQuery, planOrGroup string, weekday int) ([]PlanWindow, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if weekday >= 0 {
		rows, err = q.QueryContext(ctx, `
			SELECT id, plan_id, name, weekday, start_minute, end_minute, created_at, playlist_id
			FROM plan_windows
			WHERE plan_id = ? AND weekday = ?
			ORDER BY start_minute, id`, planOrGroup, weekday)
	} else {
		rows, err = q.QueryContext(ctx, `
			SELECT w.id, w.plan_id, w.name, w.weekday, w.start_minute, w.end_minute, w.created_at, w.playlist_id
			FROM plan_windows w
			JOIN plans p ON p.id = w.plan_id
			WHERE p.group_id = ?
			ORDER BY w.plan_id, w.weekday, w.start_minute, w.id`, planOrGroup)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlanWindow
	for rows.Next() {
		w, err := scanWindow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func loadStandard(ctx context.Context, q rowQuery, groupID string) ([]LoopRow, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT li.position, li.media_id, li.duration_seconds, m.portrait_path, m.duration_ms, m.source_width, m.source_height
		FROM loop_items li
		JOIN media m ON m.id = li.media_id
		WHERE li.group_id = ? AND li.plan_id IS NULL AND li.weekday IS NULL AND li.window_id IS NULL
		ORDER BY li.position`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanLoopRows(rows)
}

func loadOwnedLoops(ctx context.Context, q rowQuery, groupID string, out *Schedule) error {
	rows, err := q.QueryContext(ctx, `
		SELECT li.plan_id, li.weekday, li.window_id, li.position, li.media_id, li.duration_seconds, m.portrait_path, m.duration_ms, m.source_width, m.source_height
		FROM loop_items li
		JOIN media m ON m.id = li.media_id
		WHERE li.group_id = ? AND (li.plan_id IS NOT NULL OR li.window_id IS NOT NULL)
		ORDER BY li.position`, groupID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var planID, windowID sql.NullString
		var weekday sql.NullInt64
		var row LoopRow
		var portrait sql.NullString
		if err := rows.Scan(&planID, &weekday, &windowID, &row.Position, &row.MediaID, &row.DurationSeconds, &portrait, &row.DurationMs, &row.SourceWidth, &row.SourceHeight); err != nil {
			return err
		}
		row.HasPortrait = portrait.Valid && portrait.String != ""
		switch {
		case windowID.Valid:
			out.WindowLoops[windowID.String] = append(out.WindowLoops[windowID.String], row)
		case weekday.Valid && planID.Valid:
			key := DayKey(planID.String, int(weekday.Int64))
			out.DayLoops[key] = append(out.DayLoops[key], row)
		case planID.Valid:
			out.PlanLoops[planID.String] = append(out.PlanLoops[planID.String], row)
		}
	}
	return rows.Err()
}

func lockedPlan(ctx context.Context, q rowQuery, accountID, planID string) (Plan, error) {
	row := q.QueryRowContext(ctx, `
		SELECT p.id, p.group_id, p.name, p.start_date, p.end_date, p.created_at, p.playlist_id
		FROM plans p
		JOIN device_groups g ON g.id = p.group_id
		WHERE p.id = ? AND g.account_id = ?`, planID, accountID)
	return scanPlan(row)
}

func lockedWindow(ctx context.Context, q rowQuery, accountID, groupID, windowID string) (PlanWindow, error) {
	row := q.QueryRowContext(ctx, `
		SELECT w.id, w.plan_id, w.name, w.weekday, w.start_minute, w.end_minute, w.created_at, w.playlist_id
		FROM plan_windows w
		JOIN plans p ON p.id = w.plan_id
		JOIN device_groups g ON g.id = p.group_id
		WHERE w.id = ? AND p.group_id = ? AND g.account_id = ?`, windowID, groupID, accountID)
	return scanWindow(row)
}

func windowOverlaps(existing []PlanWindow, candidate PlanWindow) bool {
	for _, w := range existing {
		if w.ID == candidate.ID {
			continue
		}
		if w.StartMinute < candidate.EndMinute && candidate.StartMinute < w.EndMinute {
			return true
		}
	}
	return false
}

type rowQuery interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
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

func pinVideoDuration(ctx context.Context, q rowQuery, items []LoopDraft) error {
	for i := range items {
		var ms int
		err := q.QueryRowContext(ctx, `SELECT duration_ms FROM media WHERE id = ?`, items[i].MediaID).Scan(&ms)
		if err != nil {
			return err
		}
		if ms > 0 {
			items[i].DurationSeconds = domain.SpotSeconds(ms)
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

func scanPlan(sc scanner) (Plan, error) {
	var p Plan
	var start, end sql.NullString
	var created int64
	var playlist sql.NullString
	err := sc.Scan(&p.ID, &p.GroupID, &p.Name, &start, &end, &created, &playlist)
	if errors.Is(err, sql.ErrNoRows) {
		return Plan{}, ErrNotFound
	}
	if err != nil {
		return Plan{}, err
	}
	if start.Valid {
		p.StartDate = start.String
	}
	if end.Valid {
		p.EndDate = end.String
	}
	p.CreatedAt = fromMillis(created)
	p.PlaylistID = playlist.String
	return p, nil
}

func scanWindow(sc scanner) (PlanWindow, error) {
	var w PlanWindow
	var created int64
	var playlist sql.NullString
	err := sc.Scan(&w.ID, &w.PlanID, &w.Name, &w.Weekday, &w.StartMinute, &w.EndMinute, &created, &playlist)
	if errors.Is(err, sql.ErrNoRows) {
		return PlanWindow{}, ErrNotFound
	}
	if err != nil {
		return PlanWindow{}, err
	}
	w.CreatedAt = fromMillis(created)
	w.PlaylistID = playlist.String
	return w, nil
}
