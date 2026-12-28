package authclients

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

var ErrPublicClient = errors.New("authclients: public client has no secret")

func (s Store) RotateSecret(ctx context.Context, actor, id string) (string, time.Time, error) {
	if s.DB == nil {
		return "", time.Time{}, errMissingDB
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return "", time.Time{}, e
	}
	defer tx.Rollback()
	if e = lockAdmin(ctx, tx, actor); e != nil {
		return "", time.Time{}, e
	}
	var typ string
	e = tx.QueryRowContext(ctx, "SELECT client_type FROM oauth_clients WHERE client_id=$1 FOR UPDATE", id).Scan(&typ)
	if errors.Is(e, sql.ErrNoRows) {
		return "", time.Time{}, ErrNoClient
	}
	if e != nil {
		return "", time.Time{}, e
	}
	if typ != "confidential" {
		return "", time.Time{}, ErrPublicClient
	}
	secret := randomToken()
	digest := sha256.Sum256([]byte(secret))
	var at time.Time
	e = tx.QueryRowContext(ctx, "UPDATE oauth_clients SET client_secret_hash=$2,updated_at=clock_timestamp() WHERE client_id=$1 RETURNING updated_at", id, digest[:]).Scan(&at)
	if e != nil {
		return "", time.Time{}, e
	}
	if e = tx.Commit(); e != nil {
		return "", time.Time{}, e
	}
	return secret, at, nil
}
