package authsessions

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// Signers reading the session database must implement SignInTx and use the supplied transaction; Sign must not acquire a second connection from the same pool.
type AccessSigner interface {
	Sign(context.Context, Grant, time.Time) (string, error)
}
type Pair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

func (Pair) String() string     { return "authsessions.Pair{redacted}" }
func (p Pair) GoString() string { return p.String() }

type transactionalSigner interface {
	SignInTx(context.Context, *sql.Tx, Grant, time.Time) (string, error)
}

func preparePair(ctx context.Context, tx *sql.Tx, signer AccessSigner, g Grant, now time.Time, refresh string) (Pair, error) {
	p := Pair{RefreshToken: refresh}
	if signer != nil {
		g.Scopes = slices.Clone(g.Scopes)
		var access string
		var err error
		if ts, ok := signer.(transactionalSigner); ok {
			access, err = ts.SignInTx(ctx, tx, g, now)
		} else {
			access, err = signer.Sign(ctx, g, now)
		}
		if err != nil {
			return Pair{}, err
		}
		if access == "" {
			return Pair{}, errors.New("authsessions: empty signing result")
		}
		p.AccessToken = access
		p.ExpiresIn = 300
	}
	return p, nil
}
func (s Store) CreatePair(ctx context.Context, g Grant, signer AccessSigner) (Session, Pair, error) {
	if signer == nil {
		return Session{}, Pair{}, ErrInvalidInput
	}
	return s.create(ctx, g, signer)
}
func (s Store) RotatePair(ctx context.Context, clientID, oldToken, resource string, signer AccessSigner) (Session, Pair, error) {
	if signer == nil {
		return Session{}, Pair{}, ErrInvalidInput
	}
	return s.rotate(ctx, clientID, oldToken, resource, signer)
}
func (s Store) Create(ctx context.Context, g Grant) (Session, string, error) {
	row, p, err := s.create(ctx, g, nil)
	return row, p.RefreshToken, err
}
func (s Store) Rotate(ctx context.Context, clientID, oldToken, resource string) (Session, string, error) {
	row, p, err := s.rotate(ctx, clientID, oldToken, resource, nil)
	return row, p.RefreshToken, err
}
