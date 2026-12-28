package authclients

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

var ErrNoClient = errors.New("authclients: client not found")

// Patch locks the row while merging a partial administrative update so unrelated concurrent edits survive.
func (s Store) Patch(ctx context.Context, actor, id string, apply func(*Client) error) (Client, error) {
	if s.DB == nil {
		return Client{}, errMissingDB
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return Client{}, e
	}
	defer tx.Rollback()
	if e = lockAdmin(ctx, tx, actor); e != nil {
		return Client{}, e
	}
	c, e := scanClient(tx.QueryRowContext(ctx, "SELECT "+clientCols+" FROM oauth_clients WHERE client_id=$1 FOR UPDATE", id))
	if errors.Is(e, sql.ErrNoRows) {
		return Client{}, ErrNoClient
	}
	if e != nil {
		return Client{}, e
	}
	if e = apply(&c); e != nil {
		return Client{}, e
	}
	r := Registration{Name: c.Name, Type: c.Type, Description: c.Description, RedirectURIs: c.RedirectURIs, GrantTypes: c.GrantTypes, AllowedScopes: c.AllowedScopes}
	if e = r.Validate(); e != nil {
		return Client{}, e
	}
	enc := func(x []string) string { b, _ := json.Marshal(x); return string(b) }
	c, e = scanClient(tx.QueryRowContext(ctx, "UPDATE oauth_clients SET client_name=$2,description=$3,redirect_uris=$4::jsonb,grant_types=$5::jsonb,allowed_scopes=$6::jsonb,active=$7,updated_at=clock_timestamp() WHERE client_id=$1 RETURNING "+clientCols, id, c.Name, c.Description, enc(c.RedirectURIs), enc(c.GrantTypes), enc(c.AllowedScopes), c.Active))
	if e != nil {
		return Client{}, e
	}
	if e = tx.Commit(); e != nil {
		return Client{}, e
	}
	return c, nil
}

// Check the actor in the same transaction as the write; role changes serialize with this lock.
var errActorGone = errors.New("authclients: actor missing")
var ErrActorGone = errActorGone
var ErrBlockedActor = errors.New("authclients: actor blocked")
var ErrRoleDenied = errors.New("authclients: admin required")

func lockAdmin(ctx context.Context, tx *sql.Tx, actor string) error {
	var active bool
	var role string
	e := tx.QueryRowContext(ctx, "SELECT active,system_role FROM auth_users WHERE user_id=$1 FOR SHARE", actor).Scan(&active, &role)
	switch {
	case errors.Is(e, sql.ErrNoRows):
		return ErrActorGone
	case e != nil:
		return e
	case !active:
		return ErrBlockedActor
	case role != "admin":
		return ErrRoleDenied
	}
	return nil
}
