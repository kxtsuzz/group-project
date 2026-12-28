package authprofile_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	_ "github.com/lib/pq"
	"kanban/internal/authclients"
	"kanban/internal/authgrant"
	"kanban/internal/authkeys"
	"kanban/internal/authprofile"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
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
	// AUT-09/10 use the same live admin identity and isolated PostgreSQL schema.
	clients := authclients.Store{DB: db}
	if err := clients.Initialize(ctx); err != nil {
		t.Fatal("client schema init failed")
	}
	ch := authprofile.NewAdminClientReadHandler(issuer, keys, users, clients)
	getClient := func(path string, status int) []byte {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		w := httptest.NewRecorder()
		ch.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("admin client status %d, want %d", w.Code, status)
		}
		return w.Body.Bytes()
	}
	const cp = "/admin/clients"
	if strings.TrimSpace(string(getClient(cp, 200))) != "[]" {
		t.Fatal("empty list must be []")
	}
	client, sec, err := clients.Create(ctx, authclients.Registration{Name: "Synthetic", Type: "confidential", RedirectURIs: []string{"https://example.test/return"}, GrantTypes: []string{"authorization_code"}, AllowedScopes: []string{"core:read:write"}})
	if err != nil || sec == "" {
		t.Fatal("client fixture failed")
	}
	if _, err = db.ExecContext(ctx, "UPDATE oauth_clients SET active=false WHERE client_id=$1", client.ID); err != nil {
		t.Fatal("fixture disable failed")
	}
	var listed []map[string]json.RawMessage
	var detailClient map[string]json.RawMessage
	body := getClient(cp, 200)
	single := getClient(cp+"/"+client.ID, 200)
	if strings.Contains(string(body), sec) || strings.Contains(string(single), sec) || json.Unmarshal(body, &listed) != nil || len(listed) != 1 || json.Unmarshal(single, &detailClient) != nil || !reflect.DeepEqual(listed[0], detailClient) || len(detailClient) != 12 || string(detailClient["active"]) != "false" {
		t.Fatal("disabled client response differs or leaks secret")
	}
	for _, k := range []string{"client_id", "client_name", "client_type", "description", "redirect_uris", "response_types", "grant_types", "allowed_scopes", "token_endpoint_auth_method", "active", "created_at", "updated_at"} {
		if _, ok := detailClient[k]; !ok {
			t.Fatal("missing field " + k)
		}
	}
	getClient(cp+"/unknown", 404)
	getClient(cp+"/", 404)
	setCaller(authusers.RoleUser, true)
	getClient(cp, 403)
	getClient(cp+"/"+client.ID, 403)
	setCaller(authusers.RoleAdmin, true)
	creator := authprofile.NewAdminClientCreateHandler(issuer, keys, users, clients)
	collection := authprofile.AdminClientCollection(ch, creator)
	post := func(body string, want int) map[string]json.RawMessage {
		t.Helper()
		r := httptest.NewRequest("POST", cp, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		collection.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("registration status %d want %d", w.Code, want)
		}
		var result map[string]json.RawMessage
		if json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("invalid registration response")
		}
		return result
	}
	bodyTemplate := `{"client_name":"Test","client_type":"TYPE","redirect_uris":["https://client.example.test/cb"],"grant_types":["authorization_code"],"allowed_scopes":["core:read:write"]}`
	setCaller(authusers.RoleUser, true)
	post(strings.Replace(bodyTemplate, "TYPE", "confidential", 1), 403)
	setCaller(authusers.RoleAdmin, true)
	post(`{"client_type":"public","client_type":"confidential"}`, 400)
	for _, typ := range []string{"public", "confidential"} {
		got := post(strings.Replace(bodyTemplate, "TYPE", typ, 1), 201)
		var id string
		if json.Unmarshal(got["client_id"], &id) != nil || id == "" || string(got["active"]) != "true" {
			t.Fatal("registration missing ID/active")
		}
		ph := authprofile.NewClientPatchHandler(issuer, keys, users, clients)
		change := func(body string, want int) {
			t.Helper()
			r := httptest.NewRequest("PATCH", cp+"/"+id, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+pair.AccessToken)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			ph.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("client patch status %d want %d", w.Code, want)
			}
		}
		change(`{"client_type":"public"}`, 400)
		change(`{"client_name":"Renamed","description":null,"active":false}`, 200)
		if c, e := clients.ByID(ctx, id); e != nil || c == nil || c.Active || c.Name != "Renamed" || c.Description != nil {
			t.Fatal("client patch did not persist")
		}

		var secret *string
		if json.Unmarshal(got["client_secret"], &secret) != nil || (typ == "public") != (secret == nil) {
			t.Fatal("incorrect one-time secret policy")
		}
		if secret != nil && len(*secret) != 43 {
			t.Fatal("unexpected secret length")
		}
		rh := authprofile.NewClientRotateHandler(issuer, keys, users, clients)
		rotate := func(body string, want int) map[string]json.RawMessage {
			t.Helper()
			r := httptest.NewRequest("POST", cp+"/"+id+"/client-secret", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+pair.AccessToken)
			w := httptest.NewRecorder()
			rh.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("rotation status %d want %d", w.Code, want)
			}
			var result map[string]json.RawMessage
			if json.Unmarshal(w.Body.Bytes(), &result) != nil {
				t.Fatal("invalid response")
			}
			return result
		}
		rotate("{}", 415)
		if typ == "public" {
			rotate("", 403)
		} else {
			old := *secret
			result := rotate("", 200)
			var fresh string
			var updated time.Time
			if len(result) != 3 || json.Unmarshal(result["client_secret"], &fresh) != nil || len(fresh) != 43 || fresh == old || json.Unmarshal(result["client_secret_updated_at"], &updated) != nil || updated.IsZero() {
				t.Fatal("bad rotation response")
			}
			var stored []byte
			if db.QueryRowContext(ctx, "SELECT client_secret_hash FROM oauth_clients WHERE client_id=$1", id).Scan(&stored) != nil {
				t.Fatal("fixture read failed")
			}
			freshHash, oldHash := sha256.Sum256([]byte(fresh)), sha256.Sum256([]byte(old))
			if !bytes.Equal(stored, freshHash[:]) || bytes.Equal(stored, oldHash[:]) {
				t.Fatal("rotation did not replace the verifier")
			}
			secret = &fresh
		}

		for _, path := range []string{cp, cp + "/" + id} {
			raw := getClient(path, 200)
			if strings.Contains(string(raw), "\"client_secret\"") || strings.Contains(string(raw), "client_secret_hash") || (secret != nil && strings.Contains(string(raw), *secret)) {
				t.Fatal("secret exposed on subsequent read")
			}
		}
	}

	rc, sec, e := clients.Create(ctx, authclients.Registration{Name: "Refresh fixture", Type: "confidential", RedirectURIs: []string{"https://client.example/cb"}, GrantTypes: []string{"authorization_code", "refresh_token"}, AllowedScopes: []string{"core:read:write"}})
	if e != nil {
		t.Fatal("registration failed")
	}
	signer := authsessions.JWTSigner{Issuer: issuer, Active: keys.Active}
	_, seed, e := sessions.CreatePair(ctx, authsessions.Grant{ClientID: rc.ID, UserID: u.ID, Resource: issuer, Scopes: []string{"core:read:write"}}, signer)
	if e != nil {
		t.Fatal("seed failed")
	}
	h := authgrant.NewRefreshHandler(clients, sessions, signer)
	exchange := func(tok, secret string, resources []string, want int, expected string) string {
		t.Helper()
		v := url.Values{"client_id": {rc.ID}, "client_secret": {secret}, "grant_type": {"refresh_token"}, "refresh_token": {tok}, "scope": {"admin:read:write"}, "resource": resources}
		r := httptest.NewRequest("POST", "/oauth2/token", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var m map[string]any
		if w.Code != want || json.Unmarshal(w.Body.Bytes(), &m) != nil {
			t.Fatalf("refresh status %d want %d", w.Code, want)
		}
		if want != 200 {
			if m["error"] != expected && m["error_description"] != expected {
				t.Fatal("wrong refusal")
			}
			return ""
		}
		if len(m) != 5 || m["token_type"] != "Bearer" || m["scope"] != "core:read:write" || m["expires_in"] != float64(300) {
			t.Fatal("wrong grant")
		}
		pub, e := keys.PublicKeys(ctx)
		if e != nil {
			t.Fatal("key lookup failed")
		}
		at, _ := m["access_token"].(string)
		claim, e := authsessions.VerifyAccess(at, issuer, issuer, now, pub)
		if e != nil || claim.Subject != u.ID || claim.ClientID != rc.ID || claim.Scope != "core:read:write" {
			t.Fatal("wrong access token")
		}
		next, _ := m["refresh_token"].(string)
		if next == "" || next == tok {
			t.Fatal("missing rotation")
		}
		return next
	}
	res := []string{issuer}
	exchange(seed.RefreshToken, "wrong", res, 400, "invalid_client")
	exchange(seed.RefreshToken, sec, nil, 400, "invalid_request")
	exchange(seed.RefreshToken, sec, []string{issuer, issuer}, 400, "invalid_request")
	exchange(seed.RefreshToken, sec, []string{issuer + "/mcp"}, 400, "invalid_target")
	setCaller(authusers.RoleAdmin, false)
	exchange(seed.RefreshToken, sec, res, 403, "access_denied")
	setCaller(authusers.RoleAdmin, true)
	next := exchange(seed.RefreshToken, sec, res, 200, "")
	exchange(seed.RefreshToken, sec, res, 400, "invalid_grant")
	exchange(next, sec, res, 200, "")
	verifyDeviceGlue(t, ctx, clients, sessions, signer, keys, u.ID, issuer, now)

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
