package authkeys

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"log/slog"
	"time"
)

//go:embed schema.sql
var schema string

// Store uses the caller's PostgreSQL connection. It never logs key material.
type Store struct{ DB *sql.DB }

// PublicKey is the only key material the discovery endpoint needs.
type PublicKey struct {
	KID string
	PEM string
}

// Initialize serializes schema creation and first-key generation across processes.
// READ COMMITTED gives a waiting initializer a fresh snapshot after acquiring the lock.
func (s Store) Initialize(ctx context.Context) error {
	if s.DB == nil {
		return errors.New("authkeys: missing database")
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const initLock int64 = 0x54434c444b455953
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1::bigint)", initLock); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}

	var total, active int64
	err = tx.QueryRowContext(ctx, "SELECT count(*), count(*) FILTER (WHERE is_active) FROM taskcloud_signing_keys").Scan(&total, &active)
	if err != nil {
		return err
	}
	switch {
	case total == 0:
		if err := insertFirst(ctx, tx); err != nil {
			return err
		}
	case active != 1:
		return errors.New("authkeys: expected exactly one active signing key")
	}
	return tx.Commit()
}

func insertFirst(ctx context.Context, tx *sql.Tx) error {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	kid := base64.RawURLEncoding.EncodeToString(id[:])
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	public := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})
	_, err = tx.ExecContext(ctx, "INSERT INTO taskcloud_signing_keys (kid, algorithm, private_key, public_key, is_active) VALUES ($1,'RS256',$2,$3,true)", kid, string(priv), string(public))
	if err != nil {
		// Driver diagnostics may contain a rejected row. Do not expose it.
		return errors.New("authkeys: could not store first signing key")
	}
	return nil
}

// PublicKeys includes inactive keys so older unexpired tokens can still be verified.
func (s Store) PublicKeys(ctx context.Context) ([]PublicKey, error) {
	if s.DB == nil {
		return nil, errors.New("authkeys: missing database")
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT kid, public_key FROM taskcloud_signing_keys ORDER BY created_at, kid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]PublicKey, 0)
	for rows.Next() {
		var key PublicKey
		if err := rows.Scan(&key.KID, &key.PEM); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// SigningKey is an internal signing record and must never be returned by JWKS.
type SigningKey struct {
	KID           string
	Algorithm     string
	PrivatePEM    string `json:"-"`
	PublicPEM     string
	IsActive      bool
	CreatedAt     time.Time
	DeactivatedAt sql.NullTime
}

// Redact material in ordinary formatting and structured logs, even in debug mode.
func (k SigningKey) String() string       { return "SigningKey(" + k.KID + ")" }
func (k SigningKey) GoString() string     { return k.String() }
func (k SigningKey) LogValue() slog.Value { return slog.StringValue(k.String()) }

// Active selects the single signing record after initialization. An empty table or
// a missing active key returns sql.ErrNoRows rather than generating a replacement.
func (s Store) Active(ctx context.Context) (SigningKey, error) {
	if s.DB == nil {
		return SigningKey{}, errors.New("authkeys: missing database")
	}
	return readActive(ctx, s.DB, "")
}

func ActiveInTx(ctx context.Context, tx *sql.Tx) (SigningKey, error) {
	if tx == nil {
		return SigningKey{}, errors.New("authkeys: missing transaction")
	}
	return readActive(ctx, tx, " FOR SHARE")
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readActive(ctx context.Context, q rowQuerier, suffix string) (SigningKey, error) {
	var key SigningKey
	err := q.QueryRowContext(ctx, "SELECT kid, algorithm, private_key, public_key, is_active, created_at, deactivated_at FROM taskcloud_signing_keys WHERE is_active"+suffix).Scan(&key.KID, &key.Algorithm, &key.PrivatePEM, &key.PublicPEM, &key.IsActive, &key.CreatedAt, &key.DeactivatedAt)
	if err != nil {
		return SigningKey{}, err
	}
	return key, nil
}
