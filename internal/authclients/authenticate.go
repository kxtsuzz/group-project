package authclients

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
)

var ErrInvalidCredentials = errors.New("authclients: invalid credentials")
var ErrUnexpectedSecret = errors.New("authclients: unexpected secret")

// AuthenticateRegistered validates one active registered client from a single row snapshot.
// Never returns its stored verifier. An absent secret differs from a supplied empty value.
func (s Store) AuthenticateRegistered(ctx context.Context, id string, secrets []string) (Client, error) {
	if s.DB == nil {
		return Client{}, errMissingDB
	}
	var c Client
	var grants, scopes, redirects, hash []byte
	e := s.DB.QueryRowContext(ctx, "SELECT client_id,client_name,client_type,grant_types,allowed_scopes,redirect_uris,client_secret_hash FROM oauth_clients WHERE client_id=$1 AND active", id).Scan(&c.ID, &c.Name, &c.Type, &grants, &scopes, &redirects, &hash)
	if errors.Is(e, sql.ErrNoRows) {
		return Client{}, ErrInvalidCredentials
	}
	if e != nil {
		return Client{}, e
	}
	switch c.Type {
	case "public":
		if len(secrets) != 0 {
			return Client{}, ErrUnexpectedSecret
		}
	case "confidential":
		if len(secrets) != 1 || secrets[0] == "" {
			return Client{}, ErrInvalidCredentials
		}
		digest := sha256.Sum256([]byte(secrets[0]))
		if subtle.ConstantTimeCompare(digest[:], hash) != 1 {
			return Client{}, ErrInvalidCredentials
		}
	default:
		return Client{}, ErrInvalidCredentials
	}
	if json.Unmarshal(redirects, &c.RedirectURIs) != nil || json.Unmarshal(grants, &c.GrantTypes) != nil || json.Unmarshal(scopes, &c.AllowedScopes) != nil {
		return Client{}, errors.New("authclients: malformed registration")
	}
	c.Active = true
	return c, nil
}
