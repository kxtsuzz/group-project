package authgrant

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	_ "github.com/lib/pq"
	"kanban/internal/authclients"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresTokenExchange(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_exchange_test_" + hex.EncodeToString(nonce[:])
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
		for _, stmt := range []string{"DROP TABLE IF EXISTS " + ns + ".oauth_clients RESTRICT", "DROP TABLE IF EXISTS " + ns + ".auth_refresh_sessions RESTRICT", "DROP TABLE IF EXISTS " + ns + ".auth_users RESTRICT", "DROP FUNCTION IF EXISTS " + ns + ".auth_users_touch_updated_at() RESTRICT", "DROP TABLE IF EXISTS " + ns + ".taskcloud_signing_keys RESTRICT", "DROP TYPE IF EXISTS " + ns + ".taskcloud_signing_algorithm RESTRICT", "DROP SCHEMA " + ns + " RESTRICT"} {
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
	keys := authkeys.Store{DB: db}
	sessions := authsessions.Store{DB: db}
	users := authusers.Store{DB: db}
	clients := authclients.Store{DB: db}
	for _, fn := range []func(context.Context) error{keys.Initialize, sessions.Initialize, users.Initialize, clients.Initialize} {
		if e := fn(ctx); e != nil {
			t.Fatal(e)
		}
	}
	c, secret, e := clients.Create(ctx, authclients.Registration{Name: "exchange", Type: "confidential", RedirectURIs: []string{"https://client.example/cb"}, GrantTypes: []string{string(Exchange)}, AllowedScopes: []string{"core:read:write", "mcp:read:write", "admin:read:write"}})
	if e != nil {
		t.Fatal(e)
	}
	u, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "github", IDPUserID: "12345", DisplayName: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	issuer := "https://issuer.example"
	signer := authsessions.JWTSigner{Issuer: issuer, Active: keys.Active}
	sign := func(cid, res string, scopes []string) string {
		token, e := signer.Sign(ctx, authsessions.Grant{ClientID: cid, UserID: u.ID, Resource: res, Scopes: scopes}, time.Now().UTC())
		if e != nil {
			t.Fatal("sign failed")
		}
		return token
	}
	original := sign(c.ID, issuer+"/mcp", []string{"mcp:read:write", "core:read:write"})
	vals := url.Values{"grant_type": {string(Exchange)}, "subject_token": {original}, "subject_token_type": {accessType}, "resource": {internalCore}, "client_id": {c.ID}, "client_secret": {secret}}
	h := NewExchangeHandler(issuer, db)
	call := func(code int, reason string) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", "/oauth2/token", strings.NewReader(vals.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var m map[string]any
		if w.Code != code || json.Unmarshal(w.Body.Bytes(), &m) != nil {
			t.Fatalf("status=%d want=%d", w.Code, code)
		}
		if reason != "" && (m["error"] != reason || len(m) != 1) {
			t.Fatalf("expected rejection %s", reason)
		}
		return m
	}
	m := call(200, "")
	raw, ok := m["access_token"].(string)
	if !ok || len(m) != 5 || m["scope"] != "core:read:write" || m["expires_in"] != float64(300) || m["token_type"] != "Bearer" || m["issued_token_type"] != accessType {
		t.Fatal("wrong exchange response fields")
	}
	public, e := keys.PublicKeys(ctx)
	if e != nil {
		t.Fatal(e)
	}
	claims, e := authsessions.VerifyAccess(raw, issuer, internalCore, time.Now(), public)
	if e != nil || claims.Subject != u.ID || claims.ClientID != c.ID || claims.Scope != "core:read:write" {
		t.Fatal("wrong exchanged grant")
	}
	call(200, "")
	vals.Set("scope", "admin:read:write")
	call(400, "invalid_scope")
	vals.Del("scope")
	vals.Set("subject_token", sign("other-client", issuer+"/mcp", []string{"core:read:write"}))
	call(400, "invalid_grant")
	vals.Set("subject_token", sign(c.ID, "https://other.example", []string{"core:read:write"}))
	call(400, "invalid_grant")
	vals.Set("subject_token", original)
	vals.Set("resource", "https://other.example")
	call(400, "invalid_target")
	vals.Set("resource", issuer)
	vals.Set("client_secret", "wrong-secret")
	call(400, "invalid_client")
	vals.Set("client_secret", secret)
	if _, e = db.ExecContext(ctx, "UPDATE auth_users SET active=false WHERE user_id=$1", u.ID); e != nil {
		t.Fatal(e)
	}
	call(400, "invalid_grant")
	var n int
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM auth_refresh_sessions").Scan(&n); e != nil || n != 0 {
		t.Fatal("unexpected refresh sessions")
	}
}
