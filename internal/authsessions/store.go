package authsessions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

//go:embed schema.sql
var schema string
var errMissingDB = errors.New("authsessions: missing database")

type Store struct {
	DB  *sql.DB
	Now func() time.Time
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC().Round(time.Microsecond)
	}
	return time.Now().UTC().Round(time.Microsecond)
}
func (s Store) Initialize(ctx context.Context) error {
	if s.DB == nil {
		return errMissingDB
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(82733004)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	return tx.Commit()
}
func hashToken(clientID, token string) []byte {
	h := sha256.Sum256([]byte(clientID + token))
	return h[:]
}
func freshToken() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func requireActive(ctx context.Context, tx *sql.Tx, userID string) error {
	var active bool
	err := tx.QueryRowContext(ctx, "SELECT active FROM auth_users WHERE user_id=$1 FOR SHARE", userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
		return ErrAccessDenied
	}
	return err
}
func (s Store) create(ctx context.Context, g Grant, signer AccessSigner) (Session, Pair, error) {
	if err := g.Validate(); err != nil {
		return Session{}, Pair{}, err
	}
	if s.DB == nil {
		return Session{}, Pair{}, errMissingDB
	}
	scopes, err := json.Marshal(g.Scopes)
	if err != nil {
		return Session{}, Pair{}, err
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Session{}, Pair{}, err
	}
	defer tx.Rollback()
	if err = requireActive(ctx, tx, g.UserID); err != nil {
		return Session{}, Pair{}, err
	}
	start := s.now()
	session := Session{Grant: g, CreatedAt: start, ExpiresAt: start.Add(RefreshTTL)}
	for {
		if err := ctx.Err(); err != nil {
			return Session{}, Pair{}, err
		}
		token := freshToken()
		result, err := tx.ExecContext(ctx, "INSERT INTO auth_refresh_sessions(token_hash,client_id,user_id,resource,scope,created_at,expires_at) VALUES($1,$2,$3,$4,$5::jsonb,$6,$7) ON CONFLICT (token_hash) DO NOTHING", hashToken(g.ClientID, token), g.ClientID, g.UserID, g.Resource, string(scopes), start, session.ExpiresAt)
		if err != nil {
			return Session{}, Pair{}, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return Session{}, Pair{}, err
		}
		if n == 1 {
			pair, err := preparePair(ctx, tx, signer, g, start, token)
			if err != nil {
				return Session{}, Pair{}, err
			}
			if err = tx.Commit(); err != nil {
				return Session{}, Pair{}, err
			}
			return session, pair, nil
		}
	}
}
func (s Store) rotate(ctx context.Context, clientID, oldToken, resource string, signer AccessSigner) (Session, Pair, error) {
	if clientID == "" || oldToken == "" {
		return Session{}, Pair{}, ErrInvalidGrant
	}
	if s.DB == nil {
		return Session{}, Pair{}, errMissingDB
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Session{}, Pair{}, err
	}
	defer tx.Rollback()
	hash := hashToken(clientID, oldToken)
	var uid string
	err = tx.QueryRowContext(ctx, "SELECT user_id FROM auth_refresh_sessions WHERE token_hash=$1 AND client_id=$2", hash, clientID).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, Pair{}, ErrInvalidGrant
	}
	if err != nil {
		return Session{}, Pair{}, err
	}
	// Match Create and RevokeAll: lock the user before locking a session. Defer
	// inactive/missing user classification until after the normal grant checks.
	activeErr := requireActive(ctx, tx, uid)
	if activeErr != nil && !errors.Is(activeErr, ErrAccessDenied) {
		return Session{}, Pair{}, activeErr
	}
	var row Session
	var scopes []byte
	err = tx.QueryRowContext(ctx, "SELECT client_id,user_id,resource,scope,created_at,expires_at FROM auth_refresh_sessions WHERE token_hash=$1 AND client_id=$2 AND user_id=$3 FOR UPDATE", hash, clientID, uid).Scan(&row.ClientID, &row.UserID, &row.Resource, &scopes, &row.CreatedAt, &row.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, Pair{}, ErrInvalidGrant
	}
	if err != nil {
		return Session{}, Pair{}, err
	}
	now := s.now()
	if !row.ExpiresAt.After(now) {
		if _, err = tx.ExecContext(ctx, "DELETE FROM auth_refresh_sessions WHERE token_hash=$1 AND client_id=$2", hash, clientID); err != nil {
			return Session{}, Pair{}, err
		}
		if err = tx.Commit(); err != nil {
			return Session{}, Pair{}, err
		}
		return Session{}, Pair{}, ErrInvalidGrant
	}
	if resource == "" {
		return Session{}, Pair{}, ErrInvalidInput
	}
	if row.Resource != resource {
		return Session{}, Pair{}, ErrInvalidTarget
	}
	if err = activeErr; err != nil {
		return Session{}, Pair{}, err
	}
	if err = json.Unmarshal(scopes, &row.Scopes); err != nil {
		return Session{}, Pair{}, err
	}
	token := freshToken()
	row.ExpiresAt = now.Add(RefreshTTL)
	if _, err = tx.ExecContext(ctx, "UPDATE auth_refresh_sessions SET token_hash=$1,expires_at=$2 WHERE token_hash=$3 AND client_id=$4", hashToken(clientID, token), row.ExpiresAt, hash, clientID); err != nil {
		return Session{}, Pair{}, err
	}
	pair, err := preparePair(ctx, tx, signer, row.Grant, now, token)
	if err != nil {
		return Session{}, Pair{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, Pair{}, err
	}
	return row, pair, nil
}
