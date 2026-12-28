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

func TestPostgresAdminPatch(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_admin_patch_" + hex.EncodeToString(nonce[:])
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
	db.SetMaxOpenConns(6)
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
	issue := func(id, scope string) string {
		t.Helper()
		_, pair, e := sessions.CreatePair(ctx, authsessions.Grant{ClientID: "fixture", UserID: id, Resource: issuer, Scopes: []string{scope}}, authsessions.JWTSigner{Issuer: issuer, Active: keys.Active})
		if e != nil {
			t.Fatal("fixture signing failed")
		}
		return pair.AccessToken
	}
	aToken := issue(u.ID, "admin:read:write")
	bToken := issue(other.ID, "admin:read:write")
	weak := issue(u.ID, "core:read:write")
	server := httptest.NewServer(authprofile.NewAdminPatchHandler(issuer, keys, users))
	defer server.Close()
	type result struct {
		status  int
		updated authusers.User
		err     error
	}
	patch := func(token, id, body string) result {
		r, e := http.NewRequestWithContext(ctx, "PATCH", server.URL+"/admin/users/"+id, strings.NewReader(body))
		if e != nil {
			return result{err: e}
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		resp, e := server.Client().Do(r)
		if e != nil {
			return result{err: e}
		}
		defer resp.Body.Close()
		v := result{status: resp.StatusCode}
		if v.status == 200 {
			v.err = json.NewDecoder(resp.Body).Decode(&v.updated)
		}
		return v
	}
	expect := func(token, id, body string, want int) authusers.User {
		t.Helper()
		v := patch(token, id, body)
		if v.err != nil || v.status != want {
			t.Fatalf("PATCH status=%d want=%d", v.status, want)
		}
		return v.updated
	}
	read := func(id string) authusers.User {
		t.Helper()
		v, e := users.ByID(ctx, id)
		if e != nil || v == nil {
			t.Fatal("fixture read failed")
		}
		return *v
	}
	setCaller := func(role string, active bool) {
		t.Helper()
		if _, e := db.ExecContext(ctx, "UPDATE auth_users SET system_role=$2,active=$3 WHERE user_id=$1", u.ID, role, active); e != nil {
			t.Fatal("fixture setup failed")
		}
	}
	const rename = `{"display_name":"Changed fixture"}`
	original := read(other.ID)
	expect(aToken, other.ID, rename, 403)
	setCaller(authusers.RoleAdmin, true)
	expect(weak, other.ID, rename, 403)
	expect(aToken, u.ID, `{"active":false}`, 403)
	if read(other.ID) != original {
		t.Fatal("denied request changed target")
	}
	changed := expect(aToken, other.ID, rename, 200)
	if changed.DisplayName != "Changed fixture" || changed.ID != original.ID || changed.IDP != original.IDP || changed.IDPUserID != original.IDPUserID || changed.SystemRole != original.SystemRole || changed.Active != original.Active || !changed.CreatedAt.Equal(original.CreatedAt) || !changed.UpdatedAt.After(original.UpdatedAt) {
		t.Fatal("partial rename changed unrelated fields or lost update timestamp")
	}
	expect(aToken, other.ID, `{"system_role":"admin","active":false}`, 200)
	blocked := read(other.ID)
	if blocked.Active || blocked.SystemRole != authusers.RoleAdmin || blocked.DisplayName != changed.DisplayName || !blocked.UpdatedAt.After(changed.UpdatedAt) {
		t.Fatal("role/active change did not persist")
	}
	setCaller(authusers.RoleUser, true)
	expect(aToken, other.ID, `{"active":true}`, 403)
	setCaller(authusers.RoleAdmin, false)
	expect(aToken, other.ID, `{"active":true}`, 403)
	if read(other.ID) != blocked {
		t.Fatal("stale credentials modified target")
	}
	setCaller(authusers.RoleAdmin, true)
	expect(aToken, other.ID, `{"active":true}`, 200)
	const demote = `{"system_role":"user"}`
	start := make(chan struct{})
	out := make(chan result, 2)
	go func() { <-start; out <- patch(aToken, other.ID, demote) }()
	go func() { <-start; out <- patch(bToken, u.ID, demote) }()
	close(start)
	statuses := map[int]int{}
	for range 2 {
		select {
		case v := <-out:
			if v.err != nil {
				t.Fatal("concurrent request failed")
			}
			statuses[v.status]++
		case <-ctx.Done():
			t.Fatal("mutual demotion timed out")
		}
	}
	if statuses[200] != 1 || statuses[403] != 1 {
		t.Fatalf("mutual demotion results %v", statuses)
	}
	a, b := read(u.ID), read(other.ID)
	if !a.Active || !b.Active || a.CanAdminister() == b.CanAdminister() {
		t.Fatal("exactly one active administrator must remain")
	}
	if a.CanAdminister() {
		expect(bToken, u.ID, demote, 403)
	} else {
		expect(aToken, other.ID, demote, 403)
	}
}
