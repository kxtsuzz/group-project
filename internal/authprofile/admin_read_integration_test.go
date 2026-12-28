package authprofile_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	_ "github.com/lib/pq"
	"kanban/internal/authkeys"
	"kanban/internal/authprofile"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresAdminReads(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_admin_read_" + hex.EncodeToString(nonce[:])
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, e := url.Parse(dsn)
		if e != nil {
			t.Fatal("invalid test URL")
		}
		q := u.Query()
		q.Set("search_path", ns)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + ns
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal("unable to open test database")
	}
	defer db.Close()
	// Signing must reuse the transaction, not acquire a second pool connection.
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, e = db.ExecContext(ctx, "CREATE SCHEMA "+ns); e != nil {
		t.Fatal("could not create test schema")
	}
	defer func() {
		c, x := context.WithTimeout(context.Background(), 10*time.Second)
		defer x()
		for _, stmt := range []string{"DROP TABLE IF EXISTS " + ns + ".auth_refresh_sessions RESTRICT", "DROP TABLE IF EXISTS " + ns + ".auth_users RESTRICT", "DROP FUNCTION IF EXISTS " + ns + ".auth_users_touch_updated_at() RESTRICT", "DROP TABLE IF EXISTS " + ns + ".taskcloud_signing_keys RESTRICT", "DROP TYPE IF EXISTS " + ns + ".taskcloud_signing_algorithm RESTRICT", "DROP SCHEMA " + ns + " RESTRICT"} {
			if _, e := db.ExecContext(c, stmt); e != nil {
				t.Error("isolated schema cleanup failed")
				return
			}
		}
	}()
	var actual string
	if e = db.QueryRowContext(ctx, "select current_schema()").Scan(&actual); e != nil || actual != ns {
		t.Fatal("isolated schema required")
	}
	now := time.Now().UTC().Truncate(time.Second)
	keys := authkeys.Store{DB: db}
	users := authusers.Store{DB: db}
	sessions := authsessions.Store{DB: db, Now: func() time.Time { return now }}
	for _, init := range []func(context.Context) error{keys.Initialize, users.Initialize, sessions.Initialize} {
		if e := init(ctx); e != nil {
			t.Fatal("fixture initialize failed")
		}
	}
	u, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "github", IDPUserID: "test-123", DisplayName: "Fixture"})
	if e != nil || u == nil {
		t.Fatal("fixture user missing")
	}
	other, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "yandex", IDPUserID: "test-other", DisplayName: "Other"})
	if e != nil || other == nil {
		t.Fatal("second fixture user missing")
	}
	const issuer = "https://issuer.example.test"
	_, pair, e := sessions.CreatePair(ctx, authsessions.Grant{ClientID: "fixture-client", UserID: u.ID, Resource: issuer, Scopes: []string{"admin:read:write"}}, authsessions.JWTSigner{Issuer: issuer, Active: keys.Active})
	if e != nil || pair.AccessToken == "" {
		t.Fatal("fixture signing failed")
	}
	server := httptest.NewServer(authprofile.NewAdminReadHandler(issuer, keys, users))
	defer server.Close()
	fetch := func(path string, want int, out any) {
		t.Helper()
		r, e := http.NewRequestWithContext(ctx, "GET", server.URL+path, nil)
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		resp, e := server.Client().Do(r)
		if e != nil {
			t.Fatal("fixture HTTP failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("GET %s returned %d; want %d", path, resp.StatusCode, want)
		}
		if out != nil && json.NewDecoder(resp.Body).Decode(out) != nil {
			t.Fatal("invalid admin result JSON")
		}
	}
	const list = "/admin/users"
	detail := list + "/" + other.ID
	deny := func() { t.Helper(); fetch(list, 403, nil); fetch(detail, 403, nil) }
	setCaller := func(role string, active bool) {
		t.Helper()
		if _, e := db.ExecContext(ctx, "UPDATE auth_users SET system_role=$1,active=$2 WHERE user_id=$3", role, active, u.ID); e != nil {
			t.Fatal("synthetic role fixture failed")
		}
	}
	deny()
	setCaller(authusers.RoleAdmin, true)
	if _, e := db.ExecContext(ctx, "UPDATE auth_users SET active=false WHERE user_id=$1", other.ID); e != nil {
		t.Fatal("synthetic blocked target fixture failed")
	}
	check := func(row map[string]json.RawMessage) authusers.User {
		t.Helper()
		names := []string{"user_id", "idp", "idp_user_id", "display_name", "system_role", "active", "created_at", "updated_at"}
		if len(row) != len(names) {
			t.Fatal("unexpected field count")
		}
		for _, k := range names {
			if _, ok := row[k]; !ok {
				t.Fatalf("missing field %s", k)
			}
		}
		raw, e := json.Marshal(row)
		if e != nil {
			t.Fatal(e)
		}
		var v authusers.User
		if e = json.Unmarshal(raw, &v); e != nil {
			t.Fatal("unexpected field types")
		}
		if v.CreatedAt.IsZero() || v.UpdatedAt.Before(v.CreatedAt) {
			t.Fatal("invalid timestamps")
		}
		return v
	}
	var all []map[string]json.RawMessage
	fetch(list, 200, &all)
	if len(all) != 2 {
		t.Fatal("list should include active and blocked users")
	}
	seen := map[string]bool{}
	var blocked authusers.User
	for _, r := range all {
		v := check(r)
		seen[v.ID] = true
		switch v.ID {
		case u.ID:
			if !v.Active || v.SystemRole != authusers.RoleAdmin {
				t.Fatal("admin caller missing")
			}
		case other.ID:
			blocked = v
			if v.Active || v.SystemRole != authusers.RoleUser || v.IDP != other.IDP || v.IDPUserID != other.IDPUserID || v.DisplayName != other.DisplayName {
				t.Fatal("incorrect blocked target")
			}
		}
	}
	if !seen[u.ID] || !seen[other.ID] {
		t.Fatal("fixture users missing")
	}
	var one map[string]json.RawMessage
	fetch(detail, 200, &one)
	v := check(one)
	if v != blocked {
		t.Fatal("detail differs from list")
	}
	setCaller(authusers.RoleUser, true)
	deny()
	setCaller(authusers.RoleAdmin, false)
	deny()
}
