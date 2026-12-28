package authusers

import (
	"context"
	"crypto/rand"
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

	_ "github.com/lib/pq"
)

// Only use an explicitly provided, disposable PostgreSQL test database. Never
// fall back to the application's DSN, local credentials, or the public schema.
func TestPostgresVerifiedIdentity(t *testing.T) {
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
	s := Store{DB: control}
	if err := s.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	count := func(want int) {
		t.Helper()
		var got int
		if err := control.QueryRowContext(ctx, "SELECT count(*) FROM auth_users").Scan(&got); err != nil || got != want {
			t.Fatalf("row count %d, want %d", got, want)
		}
	}
	count(0)
	identity := Identity{IDP: "github", IDPUserID: "123", DisplayName: "Example"}
	type result struct {
		u *User
		e error
	}
	results := make(chan result, workers)
	start := make(chan struct{})
	for _, st := range stores {
		go func(st Store) { <-start; u, e := st.ResolveVerified(ctx, identity); results <- result{u, e} }(st)
	}
	close(start)
	var first *User
	for range workers {
		r := <-results
		if r.e != nil || r.u == nil {
			t.Error("verified login failed")
			continue
		}
		if first == nil {
			first = r.u
		}
		if !reflect.DeepEqual(first, r.u) {
			t.Error("first login did not converge")
		}
	}
	if t.Failed() {
		return
	}
	raw, e := base64.RawURLEncoding.Strict().DecodeString(first.ID)
	if e != nil || len(raw) != 32 || first.SystemRole != RoleUser || !first.Active || first.IDP != identity.IDP || first.IDPUserID != identity.IDPUserID || first.DisplayName != identity.DisplayName || first.CreatedAt.IsZero() || !first.CreatedAt.Equal(first.UpdatedAt) {
		t.Fatal("unexpected first-login identity or defaults")
	}
	count(1)
	other := identity
	other.IDP = "yandex"
	second, e := s.ResolveVerified(ctx, other)
	if e != nil || second == nil || second.ID == first.ID {
		t.Fatal("distinct providers must have distinct accounts")
	}
	count(2)
	identity.DisplayName = "Changed"
	again, e := s.ResolveVerified(ctx, identity)
	if e != nil || !reflect.DeepEqual(first, again) {
		t.Fatal("repeat login changed persisted fields")
	}
	if _, e = control.ExecContext(ctx, "UPDATE auth_users SET system_role='admin' WHERE user_id=$1", first.ID); e != nil {
		t.Fatal(e)
	}
	admin, e := s.ResolveVerified(ctx, identity)
	if e != nil || admin == nil || admin.ID != first.ID || !admin.CanAdminister() {
		t.Fatal("explicitly assigned role not preserved")
	}
	if !admin.UpdatedAt.After(first.UpdatedAt) || !admin.CreatedAt.Equal(first.CreatedAt) {
		t.Fatal("changed role must advance updated_at only")
	}
	if _, e = control.ExecContext(ctx, "UPDATE auth_users SET system_role=system_role WHERE user_id=$1", first.ID); e != nil {
		t.Fatal(e)
	}
	unchanged, e := s.ByID(ctx, first.ID)
	if e != nil || unchanged == nil || !unchanged.UpdatedAt.Equal(admin.UpdatedAt) || !unchanged.CreatedAt.Equal(first.CreatedAt) {
		t.Fatal("no-op update modified timestamps")
	}
	if _, e = control.ExecContext(ctx, "UPDATE auth_users SET active=false WHERE user_id=$1", first.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.Initialize(ctx); e != nil {
		t.Fatal(e)
	}
	if u, e := s.ResolveVerified(ctx, identity); u != nil || !errors.Is(e, ErrBlocked) {
		t.Fatal("blocked verified identity obtained access")
	}
	blocked, e := s.ByID(ctx, first.ID)
	if e != nil || blocked == nil || blocked.Active || blocked.SystemRole != RoleAdmin || !blocked.UpdatedAt.After(admin.UpdatedAt) || !blocked.CreatedAt.Equal(first.CreatedAt) || blocked.CanAdminister() || blocked.DisplayName != first.DisplayName {
		t.Fatal("persisted blocked account not preserved")
	}
	unrelated, e := s.ByID(ctx, second.ID)
	if e != nil || !reflect.DeepEqual(second, unrelated) || unrelated.CanAdminister() {
		t.Fatal("unrelated provider account changed")
	}
	count(2)
}
