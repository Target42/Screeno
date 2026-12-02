package store

import (
	"context"
	"database/sql"
	"errors"

	"screeno/server/internal/domain"
)

// Ads liest Gewerbe und erlaubte Werbung eines Kunden.
func (s *Store) Ads(ctx context.Context, accountID string) (domain.Ads, error) {
	var ads domain.Ads
	err := s.db.QueryRowContext(ctx,
		`SELECT trade_id, block_mode FROM accounts WHERE id = ? AND role = ?`,
		accountID, RoleCustomer).Scan(&ads.TradeID, &ads.BlockMode)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Ads{}, ErrNotFound
	}
	if err != nil {
		return domain.Ads{}, err
	}
	if ads.BlockMode == "" {
		ads.BlockMode = domain.BlockOwn
	}
	ads.Blocked = []string{}
	ads.Want = []string{}
	ads.Exclude = []string{}

	rows, err := s.db.QueryContext(ctx,
		`SELECT group_id FROM account_blocks WHERE account_id = ? ORDER BY group_id`, accountID)
	if err != nil {
		return domain.Ads{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return domain.Ads{}, err
		}
		ads.Blocked = append(ads.Blocked, id)
	}
	if err := rows.Err(); err != nil {
		return domain.Ads{}, err
	}

	cats, err := s.db.QueryContext(ctx,
		`SELECT category_id, want FROM account_categories WHERE account_id = ? ORDER BY category_id`, accountID)
	if err != nil {
		return domain.Ads{}, err
	}
	defer cats.Close()
	for cats.Next() {
		var id string
		var want int
		if err := cats.Scan(&id, &want); err != nil {
			return domain.Ads{}, err
		}
		if want == 1 {
			ads.Want = append(ads.Want, id)
			continue
		}
		ads.Exclude = append(ads.Exclude, id)
	}
	return ads, cats.Err()
}

// SaveAds ersetzt Gewerbe und erlaubte Werbung eines Kunden.
func (s *Store) SaveAds(ctx context.Context, accountID string, ads domain.Ads) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`UPDATE accounts SET trade_id = ?, block_mode = ? WHERE id = ? AND role = ?`,
		ads.TradeID, ads.BlockMode, accountID, RoleCustomer)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM account_blocks WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM account_categories WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	for _, id := range ads.Blocked {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO account_blocks (account_id, group_id) VALUES (?, ?)`, accountID, id); err != nil {
			return err
		}
	}
	for _, id := range ads.Want {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO account_categories (account_id, category_id, want) VALUES (?, ?, 1)`,
			accountID, id); err != nil {
			return err
		}
	}
	for _, id := range ads.Exclude {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO account_categories (account_id, category_id, want) VALUES (?, ?, 0)`,
			accountID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
