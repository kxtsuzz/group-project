package authusers

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"errors"
)

//go:embed schema.sql
var schema string
var errMissingDB = errors.New("authusers: database is not configured")

type Store struct{ DB *sql.DB }

func (s Store) Initialize(ctx context.Context) error {
	if s.DB == nil {
		return errMissingDB
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(82733002)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	return tx.Commit()
}

const userCols = "user_id,idp,idp_user_id,display_name,system_role,active,created_at,updated_at"

func scanUser(row *sql.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.IDP, &u.IDPUserID, &u.DisplayName, &u.SystemRole, &u.Active, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}
func (s Store) ByID(ctx context.Context, id string) (*User, error) {
	if s.DB == nil {
		return nil, errMissingDB
	}
	return scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userCols+" FROM auth_users WHERE user_id=$1", id))
}

// ResolveVerified accepts only identity data already confirmed by the identity provider.
func (s Store) ResolveVerified(ctx context.Context, i Identity) (*User, error) {
	if err := i.Validate(); err != nil {
		return nil, err
	}
	if s.DB == nil {
		return nil, errMissingDB
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		u, err := scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userCols+" FROM auth_users WHERE idp=$1 AND idp_user_id=$2", i.IDP, i.IDPUserID))
		if err != nil {
			return nil, err
		}
		if u != nil {
			if !u.Active {
				return nil, ErrBlocked
			}
			return u, nil
		}
		var token [32]byte
		rand.Read(token[:])
		id := base64.RawURLEncoding.EncodeToString(token[:])
		u, err = scanUser(s.DB.QueryRowContext(ctx, "INSERT INTO auth_users(user_id,idp,idp_user_id,display_name) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING "+userCols, id, i.IDP, i.IDPUserID, i.DisplayName))
		if err != nil {
			return nil, err
		}
		if u != nil {
			return u, nil
		}
		// A concurrent registration or a random ID collision won. Re-read under a new snapshot.
	}
}
