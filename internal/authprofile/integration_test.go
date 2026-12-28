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

func TestPostgresLiveProfiles(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_profile_test_" + hex.EncodeToString(nonce[:])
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
	_, pair, e := sessions.CreatePair(ctx, authsessions.Grant{ClientID: "fixture-client", UserID: u.ID, Resource: issuer, Scopes: []string{"core:read:write"}}, authsessions.JWTSigner{Issuer: issuer, Active: keys.Active})
	if e != nil || pair.AccessToken == "" {
		t.Fatal("fixture signing failed")
	}
	server := httptest.NewServer(authprofile.NewHandler(issuer, keys, users))
	defer server.Close()
	fetch := func(path string, status int) map[string]any {
		t.Helper()
		r, e := http.NewRequestWithContext(ctx, "GET", server.URL+path, nil)
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		resp, e := server.Client().Do(r)
		if e != nil {
			t.Fatal("fixture HTTP request failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("profile response %d; want %d", resp.StatusCode, status)
		}
		if status == 403 && resp.Header.Get("WWW-Authenticate") != "" {
			t.Fatal("blocked caller received authentication challenge")
		}
		var v map[string]any
		if json.NewDecoder(resp.Body).Decode(&v) != nil {
			t.Fatal("profile response is not JSON")
		}
		return v
	}
	if v := fetch("/users/me", 200); v["user_id"] != u.ID || v["display_name"] != u.DisplayName {
		t.Fatal("incorrect own profile")
	}
	readOther := func(name string) {
		t.Helper()
		v := fetch("/users/"+other.ID, 200)
		if len(v) != 2 || v["user_id"] != other.ID || v["display_name"] != name {
			t.Fatal("incorrect public profile")
		}
	}
	readOther(other.DisplayName)
	block := func(id string) {
		t.Helper()
		if _, e = db.ExecContext(ctx, "UPDATE auth_users SET active=false WHERE user_id=$1", id); e != nil {
			t.Fatal("could not block fixture user")
		}
	}
	block(other.ID)
	readOther(other.DisplayName + " (заблокирован)")
	block(u.ID)
	fetch("/users/me", 403)
	fetch("/users/"+other.ID, 403)
}
