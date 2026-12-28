package authprofile_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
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

func TestPostgresLogout(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_logout_test_" + hex.EncodeToString(nonce[:])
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
	db.SetMaxOpenConns(4)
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
	issue := func(id, client string) authsessions.Pair {
		t.Helper()
		_, pair, e := sessions.CreatePair(ctx, authsessions.Grant{ClientID: client, UserID: id, Resource: issuer, Scopes: []string{"core:read:write"}}, authsessions.JWTSigner{Issuer: issuer, Active: keys.Active})
		if e != nil {
			t.Fatal("unable to issue synthetic pair")
		}
		return pair
	}
	first := issue(u.ID, "client-a")
	second := issue(u.ID, "client-b")
	foreign := issue(other.ID, "client-c")
	server := httptest.NewServer(authprofile.NewLogoutHandler(issuer, keys, users, sessions))
	defer server.Close()
	logout := func() (int, int, error) {
		r, e := http.NewRequestWithContext(ctx, "POST", server.URL+"/users/me/logout", nil)
		if e != nil {
			return 0, 0, e
		}
		r.Header.Set("Authorization", "Bearer "+first.AccessToken)
		resp, e := server.Client().Do(r)
		if e != nil {
			return 0, 0, e
		}
		defer resp.Body.Close()
		var v struct {
			N *int `json:"deleted_sessions"`
		}
		if resp.StatusCode != 200 {
			return resp.StatusCode, 0, nil
		}
		e = json.NewDecoder(resp.Body).Decode(&v)
		if e != nil || v.N == nil {
			return 0, 0, errors.New("invalid response")
		}
		return resp.StatusCode, *v.N, nil
	}
	expect := func(status, n int) {
		t.Helper()
		got, count, e := logout()
		if e != nil || got != status || count != n {
			t.Fatalf("logout status/count: %d/%d, want %d/%d", got, count, status, n)
		}
	}
	rows := func(id string, want int) {
		t.Helper()
		var n int
		if e := db.QueryRowContext(ctx, "select count(*) from auth_refresh_sessions where user_id=$1", id).Scan(&n); e != nil || n != want {
			t.Fatalf("session rows %d, want %d", n, want)
		}
	}
	if _, e = db.ExecContext(ctx, "UPDATE auth_users SET active=false WHERE user_id=$1", u.ID); e != nil {
		t.Fatal("fixture block failed")
	}
	expect(403, 0)
	rows(u.ID, 2)
	rows(other.ID, 1)
	if _, e = db.ExecContext(ctx, "UPDATE auth_users SET active=true WHERE user_id=$1", u.ID); e != nil {
		t.Fatal("fixture unblock failed")
	}
	expect(200, 2)
	expect(200, 0)
	for c, p := range map[string]authsessions.Pair{"client-a": first, "client-b": second} {
		if _, _, e = sessions.Rotate(ctx, c, p.RefreshToken, issuer); !errors.Is(e, authsessions.ErrInvalidGrant) {
			t.Fatal("revoked refresh accepted")
		}
	}
	public, e := keys.PublicKeys(ctx)
	if e != nil {
		t.Fatal("public keys unavailable")
	}
	if _, e = authsessions.VerifyAccess(first.AccessToken, issuer, issuer, now.Add(299*time.Second), public); e != nil {
		t.Fatal("logout invalidated unexpired access token")
	}
	if _, e = authsessions.VerifyAccess(first.AccessToken, issuer, issuer, now.Add(301*time.Second), public); e == nil {
		t.Fatal("expired access token accepted")
	}
	race := issue(u.ID, "client-r")
	raceDB, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal("second test pool failed")
	}
	defer raceDB.Close()
	var actualRace string
	if e = raceDB.QueryRowContext(ctx, "select current_schema()").Scan(&actualRace); e != nil || actualRace != ns {
		t.Fatal("second pool schema differs")
	}
	racer := authsessions.Store{DB: raceDB, Now: func() time.Time { return now }}
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() { <-start; _, _, e := racer.Rotate(ctx, "client-r", race.RefreshToken, issuer); done <- e }()
	close(start)
	expect(200, 1)
	select {
	case e := <-done:
		if e != nil && !errors.Is(e, authsessions.ErrInvalidGrant) {
			t.Fatal("unexpected concurrent rotation failure")
		}
	case <-ctx.Done():
		t.Fatal("concurrent operation timed out")
	}
	rows(u.ID, 0)
	rows(other.ID, 1)
	if _, _, e = sessions.Rotate(ctx, "client-c", foreign.RefreshToken, issuer); e != nil {
		t.Fatal("unrelated user refresh no longer works")
	}
}
