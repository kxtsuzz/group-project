package authsessions

import (
	"context"
	"database/sql"
	"errors"
)

var ErrUserNotFound = errors.New("authsessions: user not found")

// RevokeAll is for the authenticated subject, never an unverified request parameter.
func (s Store) RevokeAll(ctx context.Context, userID string) (int64, error) {
	if s.DB == nil {
		return 0, errMissingDB
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var active bool
	err = tx.QueryRowContext(ctx, "SELECT active FROM auth_users WHERE user_id=$1 FOR UPDATE", userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrUserNotFound
	}
	if err != nil {
		return 0, err
	}
	if !active {
		return 0, ErrAccessDenied
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM auth_refresh_sessions WHERE user_id=$1", userID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
