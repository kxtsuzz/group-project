package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"github.com/alicebob/miniredis/v2"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
	"kanban/internal/authclients"
	"kanban/internal/authkeys"
	"kanban/internal/authrequest"
	"kanban/internal/authsessions"
	"kanban/internal/authstate"
	"kanban/internal/authusers"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresCombinedTokenEndpoint(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_combined_test_" + hex.EncodeToString(nonce[:])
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
	const issuer = "https://issuer.example"
	const exchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	const access = "urn:ietf:params:oauth:token-type:access_token"
	c, secret, e := clients.Create(ctx, authclients.Registration{Name: "fixture", Type: "confidential", RedirectURIs: []string{"https://example.test/cb"}, GrantTypes: []string{"authorization_code", "refresh_token", exchange}, AllowedScopes: []string{"core:read:write", "mcp:read:write"}})
	if e != nil {
		t.Fatal("client setup")
	}
	u, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "github", IDPUserID: "12345", DisplayName: "fixture"})
	if e != nil {
		t.Fatal("user setup")
	}
	// Seed the first pair internally. This is not an end-to-end external login test.
	g := authsessions.Grant{ClientID: c.ID, UserID: u.ID, Resource: issuer + "/mcp", Scopes: []string{"mcp:read:write", "core:read:write"}}
	_, p, e := sessions.CreatePair(ctx, g, authsessions.JWTSigner{Issuer: issuer, Active: keys.Active})
	if e != nil {
		t.Fatal("initial pair")
	}
	mux := http.NewServeMux()
	registerTokenRoute(mux, issuer, db, nil)
	call := func(v url.Values, status int, reason string) map[string]any {
		t.Helper()
		v.Set("client_id", c.ID)
		v.Set("client_secret", secret)
		r := httptest.NewRequest("POST", "/oauth2/token", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var m map[string]any
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &m) != nil {
			t.Fatalf("status=%d want=%d", w.Code, status)
		}
		if reason != "" && m["error"] != reason {
			t.Fatalf("expected error %s", reason)
		}
		return m
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "resource": {g.Resource}, "refresh_token": {p.RefreshToken}}
	r := call(refresh, 200, "")
	rotated, rok := r["refresh_token"].(string)
	subject, sok := r["access_token"].(string)
	if !rok || rotated == "" || rotated == p.RefreshToken || !sok || subject == "" {
		t.Fatal("rotation failed")
	}
	call(refresh, 400, "invalid_grant")
	count := func() {
		t.Helper()
		var n int
		if db.QueryRowContext(ctx, "select count(*) from auth_refresh_sessions").Scan(&n) != nil || n != 1 {
			t.Fatal("expected exactly one refresh session")
		}
	}
	count()
	x := call(url.Values{"grant_type": {exchange}, "resource": {"urn:core:internal"}, "subject_token_type": {access}, "subject_token": {subject}}, 200, "")
	if _, ok := x["refresh_token"]; ok {
		t.Fatal("unexpected refresh token")
	}
	if x["scope"] != "core:read:write" || x["issued_token_type"] != access {
		t.Fatal("unexpected exchange claims")
	}
	public, e := keys.PublicKeys(ctx)
	if e != nil {
		t.Fatal("JWKS")
	}
	token, _ := x["access_token"].(string)
	claims, e := authsessions.VerifyAccess(token, issuer, "urn:core:internal", time.Now(), public)
	if e != nil || claims.Subject != u.ID || claims.ClientID != c.ID || claims.Scope != "core:read:write" {
		t.Fatal("invalid exchanged JWT")
	}
	count()
	for _, unsupported := range []string{"authorization_code", "urn:ietf:params:oauth:grant-type:device_code", "bogus"} {
		call(url.Values{"grant_type": {unsupported}}, 400, "unsupported_grant_type")
	}
	count()
	rs := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer rs.Close()
	mux = http.NewServeMux()
	registerTokenRoute(mux, issuer, db, &authstate.DeviceStore{Redis: rs})
	v := oauth2.GenerateVerifier()
	req := authrequest.Request{ClientID: c.ID, Provider: "github", RedirectURI: c.RedirectURIs[0], ChallengeMethod: "S256", Challenge: oauth2.S256ChallengeFromVerifier(v), Resource: g.Resource, Scopes: g.Scopes}
	code := browserLogin(t, mux, clients, authstate.CodeStore{Redis: rs}, issuer, req)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "resource": {g.Resource}, "redirect_uri": {req.RedirectURI}, "code_verifier": {v, v}}
	call(form, 400, "invalid_request")
	form.Set("code_verifier", v)
	first := call(form, 200, "")
	if first["expires_in"] != float64(300) || first["token_type"] != "Bearer" || first["refresh_token"] == nil {
		t.Fatal("missing token fields")
	}
	jwt, _ := first["access_token"].(string)
	verified, err := authsessions.VerifyAccess(jwt, issuer, g.Resource, time.Now(), public)
	if err != nil || verified.Subject != u.ID || verified.ClientID != c.ID {
		t.Fatal("wrong code grant")
	}
	call(form, 400, "invalid_grant")
	req.Provider = "yandex"
	mux = http.NewServeMux()
	registerTokenRoute(mux, issuer, db, &authstate.DeviceStore{Redis: rs})
	form.Set("code", browserLogin(t, mux, clients, authstate.CodeStore{Redis: rs}, issuer, req))
	second := call(form, 200, "")
	yToken, _ := second["access_token"].(string)
	y, err := authsessions.VerifyAccess(yToken, issuer, g.Resource, time.Now(), public)
	if err != nil || y.Subject == u.ID || y.Subject == "" {
		t.Fatal("provider identities merged")
	}
}
