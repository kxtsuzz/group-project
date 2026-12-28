package authsessions

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"kanban/internal/authkeys"
	"kanban/internal/authusers"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type failingPairSigner struct{}

func (failingPairSigner) Sign(context.Context, Grant, time.Time) (string, error) {
	return "", errors.New("synthetic signing failure")
}
func TestPostgresSignedPair(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_pair_test_" + hex.EncodeToString(nonce[:])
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
	now := time.Date(2031, 4, 1, 0, 0, 0, 0, time.UTC)
	keys := authkeys.Store{DB: db}
	users := authusers.Store{DB: db}
	sessions := Store{DB: db, Now: func() time.Time { return now }}
	for _, init := range []func(context.Context) error{keys.Initialize, users.Initialize, sessions.Initialize} {
		if e := init(ctx); e != nil {
			t.Fatal("fixture initialize failed")
		}
	}
	u, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "github", IDPUserID: "test-123", DisplayName: "Fixture"})
	if e != nil || u == nil {
		t.Fatal("fixture user missing")
	}
	g := Grant{ClientID: "fixture-client", UserID: u.ID, Resource: "https://resource.example.test", Scopes: []string{"core:read:write"}}
	issuer := "https://issuer.example.test"
	signer := JWTSigner{Issuer: issuer, Active: keys.Active}
	public, e := keys.PublicKeys(ctx)
	if e != nil || len(public) != 1 {
		t.Fatal("fixture public key missing")
	}
	verify := func(p Pair) {
		t.Helper()
		if p.ExpiresIn != 300 || p.RefreshToken == "" || p.AccessToken == "" {
			t.Fatal("invalid pair")
		}
		c, e := VerifyAccess(p.AccessToken, issuer, g.Resource, now, public)
		if e != nil || c.Subject != u.ID || c.ClientID != g.ClientID || c.ExpiresAt != now.Unix()+300 || c.IssuedAt != now.Unix() || c.Scope != "core:read:write" {
			t.Fatal("invalid issued access token")
		}
		var leak bool
		if e = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM auth_refresh_sessions s WHERE strpos(to_jsonb(s)::text,$1)>0 OR strpos(to_jsonb(s)::text,$2)>0)", p.AccessToken, p.RefreshToken).Scan(&leak); e != nil || leak {
			t.Fatal("unexpected raw token storage")
		}
	}
	count := func(want int) {
		t.Helper()
		var n int
		if e := db.QueryRowContext(ctx, "select count(*) from auth_refresh_sessions").Scan(&n); e != nil || n != want {
			t.Fatal("unexpected persisted session count")
		}
	}
	_, failed, e := sessions.CreatePair(ctx, g, failingPairSigner{})
	if e == nil || failed.AccessToken != "" || failed.RefreshToken != "" {
		t.Fatal("signer failure must not issue pair")
	}
	count(0)
	s, p, e := sessions.CreatePair(ctx, g, signer)
	if e != nil || !s.ExpiresAt.Equal(now.Add(RefreshTTL)) {
		t.Fatal("create pair failed")
	}
	verify(p)
	count(1)
	now = now.Add(time.Minute)
	_, failed, e = sessions.RotatePair(ctx, g.ClientID, p.RefreshToken, g.Resource, failingPairSigner{})
	if e == nil || failed.AccessToken != "" || failed.RefreshToken != "" {
		t.Fatal("failed rotation returned tokens")
	}
	count(1)
	s2, p2, e := sessions.RotatePair(ctx, g.ClientID, p.RefreshToken, g.Resource, signer)
	if e != nil || !s2.CreatedAt.Equal(s.CreatedAt) || !s2.ExpiresAt.Equal(now.Add(RefreshTTL)) || p2.RefreshToken == p.RefreshToken || p2.AccessToken == p.AccessToken {
		t.Fatal("failed signing consumed the previous refresh or rotation failed")
	}
	verify(p2)
	count(1)
}
