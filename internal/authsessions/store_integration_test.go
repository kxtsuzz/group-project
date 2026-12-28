package authsessions

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"kanban/internal/authusers"

	_ "github.com/lib/pq"
)

// Only use an explicitly provided, disposable PostgreSQL test database. Never
// fall back to the application's DSN, local credentials, or the public schema.
func TestPostgresRefreshLifecycle(t *testing.T) {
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
			"DROP TABLE IF EXISTS " + schemaName + ".auth_refresh_sessions RESTRICT",
			"DROP TABLE IF EXISTS " + schemaName + ".auth_users RESTRICT",
			"DROP FUNCTION IF EXISTS " + schemaName + ".auth_users_touch_updated_at() RESTRICT",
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
	now := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range stores {
		stores[i].Now = func() time.Time { return now }
	}
	s := stores[0]
	if e := s.Initialize(ctx); e != nil {
		t.Fatal(e)
	}
	users := authusers.Store{DB: control}
	if e := users.Initialize(ctx); e != nil {
		t.Fatal(e)
	}
	user, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "github", IDPUserID: "synthetic-111", DisplayName: "Synthetic"})
	if e != nil || user == nil {
		t.Fatal("cannot create test user")
	}
	g := Grant{ClientID: "integration-client", UserID: user.ID, Resource: "https://example.test/api", Scopes: []string{"core:read:write", "mcp:read:write"}}
	missing := g
	missing.UserID = base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if _, token, e := s.Create(ctx, missing); !errors.Is(e, ErrAccessDenied) || token != "" {
		t.Fatal("missing user must not receive a session")
	}
	first, raw, e := s.Create(ctx, g)
	if e != nil || !first.CreatedAt.Equal(now) || !first.ExpiresAt.Equal(now.Add(30*24*time.Hour)) || !reflect.DeepEqual(first.Grant, g) {
		t.Fatal("invalid new session")
	}
	checkDB := func(token string) {
		t.Helper()
		b, e := base64.RawURLEncoding.Strict().DecodeString(token)
		if e != nil || len(b) != 32 {
			t.Fatal("invalid token encoding")
		}
		var count int
		var hash []byte
		var leaks bool
		if e := control.QueryRowContext(ctx, "SELECT count(*) FROM auth_refresh_sessions").Scan(&count); e != nil || count != 1 {
			t.Fatal("expected single session")
		}
		if e := control.QueryRowContext(ctx, "SELECT token_hash, strpos(to_jsonb(s)::text,$1)>0 FROM auth_refresh_sessions s", token).Scan(&hash, &leaks); e != nil {
			t.Fatal("failed to inspect isolated session")
		}
		want := sha256.Sum256([]byte(g.ClientID + token))
		if leaks || !bytes.Equal(hash, want[:]) {
			t.Fatal("stored session is not opaque and digest-only")
		}
	}
	checkDB(raw)
	if _, _, e = s.Rotate(ctx, "other-client", raw, g.Resource); !errors.Is(e, ErrInvalidGrant) {
		t.Fatal("foreign client should receive invalid_grant")
	}
	if _, _, e = s.Rotate(ctx, g.ClientID, raw, "https://other.test/api"); !errors.Is(e, ErrInvalidTarget) {
		t.Fatal("wrong resource should receive invalid_target")
	}
	checkDB(raw)
	if _, e = control.ExecContext(ctx, "UPDATE auth_users SET active=false WHERE user_id=$1", user.ID); e != nil {
		t.Fatal("cannot block synthetic user")
	}
	if _, token, e := s.Create(ctx, g); !errors.Is(e, ErrAccessDenied) || token != "" {
		t.Fatal("blocked user must not receive a session")
	}
	if _, token, e := s.Rotate(ctx, g.ClientID, raw, g.Resource); !errors.Is(e, ErrAccessDenied) || token != "" {
		t.Fatal("blocked user must not renew")
	}
	checkDB(raw)
	if _, e = control.ExecContext(ctx, "UPDATE auth_users SET active=true WHERE user_id=$1", user.ID); e != nil {
		t.Fatal("cannot unblock synthetic user")
	}
	now = now.Add(12 * time.Hour)
	// Existing row passes the constraint; any renewal extending the expiry fails.
	if _, e = control.ExecContext(ctx, "ALTER TABLE auth_refresh_sessions ADD CONSTRAINT fixture_no_renew CHECK (expires_at <= TIMESTAMPTZ '2031-01-31 00:00:00+00')"); e != nil {
		t.Fatal("cannot install test fixture")
	}
	if _, returned, err := s.Rotate(ctx, g.ClientID, raw, g.Resource); err == nil || returned != "" {
		t.Fatal("failed database update must not yield a token")
	}
	checkDB(raw)
	if _, e = control.ExecContext(ctx, "ALTER TABLE auth_refresh_sessions DROP CONSTRAINT fixture_no_renew"); e != nil {
		t.Fatal("cannot release test fixture")
	}
	type result struct {
		sess  Session
		token string
		err   error
	}
	out := make(chan result, workers)
	start := make(chan struct{})
	for _, store := range stores {
		go func(st Store) {
			<-start
			v, k, e := st.Rotate(ctx, g.ClientID, raw, g.Resource)
			out <- result{v, k, e}
		}(store)
	}
	close(start)
	wins := 0
	var winner result
	for range workers {
		r := <-out
		if r.err == nil {
			wins++
			winner = r
		} else if !errors.Is(r.err, ErrInvalidGrant) || r.token != "" {
			t.Error("expected invalid grant for consumed token")
		}
	}
	if wins != 1 || winner.token == raw || !reflect.DeepEqual(winner.sess.Grant, g) || !winner.sess.CreatedAt.Equal(first.CreatedAt) || !winner.sess.ExpiresAt.Equal(now.Add(30*24*time.Hour)) {
		t.Fatal("concurrent renewal must yield exactly one unchanged grant with extended expiry")
	}
	if _, _, e = s.Rotate(ctx, g.ClientID, raw, g.Resource); !errors.Is(e, ErrInvalidGrant) {
		t.Fatal("old token accepted after renewal")
	}
	checkDB(winner.token)
	now = winner.sess.ExpiresAt.Add(time.Second)
	if _, _, e = s.Rotate(ctx, g.ClientID, winner.token, g.Resource); !errors.Is(e, ErrInvalidGrant) {
		t.Fatal("expired token did not return invalid_grant")
	}
	var count int
	if e = control.QueryRowContext(ctx, "SELECT count(*) FROM auth_refresh_sessions").Scan(&count); e != nil || count != 0 {
		t.Fatal("expired fixture was not removed")
	}
}
