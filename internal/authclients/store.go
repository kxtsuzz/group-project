package authclients

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
)

//go:embed schema.sql
var schema string
var errMissingDB = errors.New("authclients: database is not configured")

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
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(82733018)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	return tx.Commit()
}
func randomToken() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

const clientCols = "client_id,client_name,client_type,description,redirect_uris,grant_types,allowed_scopes,response_types,token_endpoint_auth_method,active,created_at,updated_at"

func scanClient(row interface{ Scan(...any) error }) (Client, error) {
	var c Client
	var uris, grants, scopes, responses []byte
	err := row.Scan(&c.ID, &c.Name, &c.Type, &c.Description, &uris, &grants, &scopes, &responses, &c.TokenEndpointAuthMethod, &c.Active, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return Client{}, err
	}
	for _, p := range []struct {
		b   []byte
		out *[]string
	}{{uris, &c.RedirectURIs}, {grants, &c.GrantTypes}, {scopes, &c.AllowedScopes}, {responses, &c.ResponseTypes}} {
		if err = json.Unmarshal(p.b, p.out); err != nil {
			return Client{}, err
		}
	}
	return c, nil
}
func (s Store) Create(ctx context.Context, r Registration) (Client, string, error) {
	if err := r.Validate(); err != nil {
		return Client{}, "", err
	}
	if s.DB == nil {
		return Client{}, "", errMissingDB
	}
	secret := ""
	var digest []byte
	if r.Type == "confidential" {
		secret = randomToken()
		d := sha256.Sum256([]byte(secret))
		digest = d[:]
	}
	encode := func(v []string) string {
		if v == nil {
			v = []string{}
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	for {
		if err := ctx.Err(); err != nil {
			return Client{}, "", err
		}
		id := randomToken()
		row := s.DB.QueryRowContext(ctx, "INSERT INTO oauth_clients(client_id,client_name,client_type,description,redirect_uris,grant_types,allowed_scopes,client_secret_hash) VALUES ($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7::jsonb,$8) ON CONFLICT (client_id) DO NOTHING RETURNING "+clientCols, id, r.Name, r.Type, r.Description, encode(r.RedirectURIs), encode(r.GrantTypes), encode(r.AllowedScopes), digest)
		c, err := scanClient(row)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Client{}, "", err
		}
		return c, secret, nil
	}
}
func (s Store) FindActive(ctx context.Context, id string) (*Client, error) {
	if len(id) != 43 {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(id)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != id {
		return nil, nil
	}
	if s.DB == nil {
		return nil, errMissingDB
	}
	c, err := scanClient(s.DB.QueryRowContext(ctx, "SELECT "+clientCols+" FROM oauth_clients WHERE client_id=$1 AND active", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// List includes disabled clients for administrative reads. clientCols excludes secret hashes.
func (s Store) List(ctx context.Context) ([]Client, error) {
	if s.DB == nil {
		return nil, errors.New("authclients: missing database")
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT "+clientCols+" FROM oauth_clients ORDER BY created_at,client_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Client, 0)
	for rows.Next() {
		c, e := scanClient(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	if e := rows.Err(); e != nil {
		return nil, e
	}
	return out, nil
}
func (s Store) ByID(ctx context.Context, id string) (*Client, error) {
	if s.DB == nil {
		return nil, errors.New("authclients: missing database")
	}
	c, e := scanClient(s.DB.QueryRowContext(ctx, "SELECT "+clientCols+" FROM oauth_clients WHERE client_id=$1", id))
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &c, nil
}
