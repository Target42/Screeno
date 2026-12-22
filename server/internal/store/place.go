package store

import (
	"context"
	"database/sql"
	"errors"

	"screeno/server/internal/place"
)

// SetAccountPlace speichert die Adresse des Kunden. Sie ist der Vorschlag für neue Geräte.
func (s *Store) SetAccountPlace(ctx context.Context, accountID string, p place.Place) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE accounts
		SET address = ?, latitude = ?, longitude = ?, timezone = ?
		WHERE id = ?`, p.Address, p.Latitude, p.Longitude, p.Timezone, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// ClearAccountPlace entfernt die Adresse des Kunden.
func (s *Store) ClearAccountPlace(ctx context.Context, accountID string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE accounts
		SET address = NULL, latitude = NULL, longitude = NULL, timezone = NULL
		WHERE id = ?`, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// SetGroupPlace speichert den Standortvorschlag einer Gruppe.
func (s *Store) SetGroupPlace(ctx context.Context, accountID, groupID string, p place.Place) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ownGroup(ctx, tx, accountID, groupID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE device_groups
		SET address = ?, latitude = ?, longitude = ?, timezone = ?
		WHERE id = ?`, p.Address, p.Latitude, p.Longitude, p.Timezone, groupID); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearGroupPlace entfernt den Vorschlag der Gruppe. Danach gilt wieder die Adresse des Kunden.
func (s *Store) ClearGroupPlace(ctx context.Context, accountID, groupID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ownGroup(ctx, tx, accountID, groupID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE device_groups
		SET address = NULL, latitude = NULL, longitude = NULL, timezone = NULL
		WHERE id = ?`, groupID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeviceOf liefert ein gekoppeltes Gerät des Accounts.
func (s *Store) DeviceOf(ctx context.Context, accountID, deviceID string) (Device, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ? AND account_id = ?`, deviceID, accountID)
	d, err := scanDevice(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	return d, err
}

// SetDevicePlace speichert den Standort des Displays. Der Vorschlag bleibt davon unberührt.
func (s *Store) SetDevicePlace(ctx context.Context, accountID, deviceID string, p place.Place) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE devices
		SET address = ?, latitude = ?, longitude = ?, timezone = ?
		WHERE id = ? AND account_id = ?`,
		p.Address, p.Latitude, p.Longitude, p.Timezone, deviceID, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// ClearDevicePlace löscht den gespeicherten Standort. Die Zeitzone fällt auf Europe/Berlin zurück.
func (s *Store) ClearDevicePlace(ctx context.Context, accountID, deviceID string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE devices
		SET address = NULL, latitude = NULL, longitude = NULL, timezone = NULL
		WHERE id = ? AND account_id = ?`, deviceID, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// SetDeviceOrientation speichert quer, quer überkopf oder hochkant und die Kante unten.
func (s *Store) SetDeviceOrientation(ctx context.Context, accountID, deviceID, orientation, bottomEdge string) error {
	var edge any
	if bottomEdge != "" {
		edge = bottomEdge
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE devices
		SET orientation = ?, bottom_edge = ?
		WHERE id = ? AND account_id = ?`, orientation, edge, deviceID, accountID)
	if err != nil {
		return err
	}
	return oneRow(res)
}

func copySuggestion(ctx context.Context, tx *sql.Tx, deviceID, accountID, groupID string) error {
	dev, err := scanDevice(tx.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ?`, deviceID))
	if err != nil {
		return err
	}
	if dev.Place.Set {
		return nil
	}
	suggestion, err := loadPlace(ctx, tx, `SELECT address, latitude, longitude, timezone FROM device_groups WHERE id = ? AND account_id = ?`, groupID, accountID)
	if err != nil {
		return err
	}
	if !suggestion.Set {
		suggestion, err = loadPlace(ctx, tx, `SELECT address, latitude, longitude, timezone FROM accounts WHERE id = ?`, accountID)
		if err != nil {
			return err
		}
	}
	if !suggestion.Set {
		return nil
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE devices
		SET address = ?, latitude = ?, longitude = ?, timezone = ?
		WHERE id = ?`, suggestion.Address, suggestion.Latitude, suggestion.Longitude, suggestion.Timezone, deviceID)
	return err
}

func loadPlace(ctx context.Context, tx *sql.Tx, query string, args ...any) (place.Place, error) {
	var address, timezone sql.NullString
	var latitude, longitude sql.NullFloat64
	err := tx.QueryRowContext(ctx, query, args...).Scan(&address, &latitude, &longitude, &timezone)
	if errors.Is(err, sql.ErrNoRows) {
		return place.Place{}, nil
	}
	if err != nil {
		return place.Place{}, err
	}
	return readPlace(address, latitude, longitude, timezone), nil
}

func oneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func boolInt(on bool) int {
	if on {
		return 1
	}
	return 0
}
