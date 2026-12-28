package authkeys

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Only use an explicitly provided, disposable PostgreSQL test database. Never
// fall back to the application's DSN, local credentials, or the public schema.
func TestPostgresConcurrentInitialization(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TASKCLOUD_TEST_POSTGRES_DSN to an explicitly disposable PostgreSQL test database")
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	schemaName := "taskcloud_test_" + hex.EncodeToString(nonce[:])
	scopedDSN := dsn + " search_path=" + schemaName
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid PostgreSQL test URL")
		}
		q := u.Query()
		q.Set("search_path", schemaName)
		u.RawQuery = q.Encode()
		scopedDSN = u.String()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	open := func() *sql.DB {
		t.Helper()
		db, err := sql.Open("postgres", scopedDSN)
		if err != nil {
			t.Fatal("could not open PostgreSQL test DSN")
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	control := open()
	// No IF NOT EXISTS: if creation fails, do not inspect or clean this namespace.
	if _, err := control.ExecContext(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal("unable to create a fresh schema in the explicit test database")
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		// RESTRICT (the default) prevents cleanup from cascading into other schemas.
		for _, stmt := range []string{
			"DROP TABLE IF EXISTS " + schemaName + ".taskcloud_signing_keys RESTRICT",
			"DROP TYPE IF EXISTS " + schemaName + ".taskcloud_signing_algorithm RESTRICT",
			"DROP SCHEMA " + schemaName + " RESTRICT",
		} {
			if _, err := control.ExecContext(cleanupCtx, stmt); err != nil {
				t.Errorf("cleanup of isolated test schema failed: %v", err)
				return
			}
		}
	})
	const workers = 4
	stores := make([]Store, workers)
	pids := make(map[int]bool)
	for i := range stores {
		db := open()
		db.SetMaxOpenConns(1)
		var actual string
		var pid int
		if err := db.QueryRowContext(ctx, "SELECT current_schema(), pg_backend_pid()").Scan(&actual, &pid); err != nil || actual != schemaName {
			t.Fatal("worker is not connected to its isolated test schema")
		}
		if pids[pid] {
			t.Fatal("concurrency test requires distinct PostgreSQL sessions; use a direct DSN")
		}
		pids[pid] = true
		stores[i] = Store{DB: db}
	}
	start := make(chan struct{})
	results := make(chan error, workers)
	for _, store := range stores {
		go func(s Store) { <-start; results <- s.Initialize(ctx) }(store)
	}
	close(start)
	for range workers {
		if err := <-results; err != nil {
			t.Errorf("concurrent initializer: %v", err)
		}
	}
	if t.Failed() {
		return
	}
	var rows, active int
	if err := control.QueryRowContext(ctx, "SELECT count(*), count(*) FILTER (WHERE is_active) FROM taskcloud_signing_keys").Scan(&rows, &active); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || active != 1 {
		t.Fatalf("after concurrent startup: rows=%d, active=%d; want 1, 1", rows, active)
	}
	before, err := stores[0].PublicKeys(ctx)
	if err != nil || len(before) != 1 || before[0].KID == "" || before[0].PEM == "" {
		t.Fatal("expected exactly one public key after concurrent startup")
	}
	first, err := stores[0].Active(ctx)
	if err != nil || first.KID != before[0].KID || first.Algorithm != "RS256" || !first.IsActive || first.CreatedAt.IsZero() || first.DeactivatedAt.Valid || first.PublicPEM != before[0].PEM {
		t.Fatal("unexpected active key metadata or mismatching published key")
	}
	id, err := base64.RawURLEncoding.DecodeString(first.KID)
	if err != nil || len(id) != 16 {
		t.Fatal("kid must encode 16 bytes as base64url without padding")
	}
	privateBlock, _ := pem.Decode([]byte(first.PrivatePEM))
	publicBlock, _ := pem.Decode([]byte(first.PublicPEM))
	if privateBlock == nil || publicBlock == nil {
		t.Fatal("expected PEM key material")
	}
	private, err := x509.ParsePKCS1PrivateKey(privateBlock.Bytes)
	if err != nil {
		t.Fatal("invalid stored RSA private key")
	}
	public, err := x509.ParsePKIXPublicKey(publicBlock.Bytes)
	pub, ok := public.(*rsa.PublicKey)
	if err != nil || !ok || !private.PublicKey.Equal(pub) {
		t.Fatal("stored private and published public keys do not match")
	}
	if err := stores[1].Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := stores[2].Active(ctx)
	if err != nil || again.KID != first.KID {
		t.Fatal("active key changed after repeated startup")
	}
	after, err := stores[2].PublicKeys(ctx)
	if err != nil || len(after) != 1 || after[0] != before[0] {
		t.Fatal("repeated startup changed the persisted public key")
	}
}
