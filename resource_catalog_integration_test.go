package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	_ "github.com/lib/pq"
	"kanban/internal/authclients"
	"kanban/internal/authgrant"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPostgresExchangeResourceVisibility(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable test database")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		t.Fatal(e)
	}
	ns := "taskcloud_resource_test_" + hex.EncodeToString(nonce[:])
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
	adapterPath, e := filepath.Abs("telegram/catalog_adapter.py")
	if e != nil {
		t.Fatal("fixture path")
	}
	if demo := os.Getenv("TASKCLOUD_TEST_DEMO_DIR"); demo != "" {
		if !filepath.IsAbs(demo) || filepath.Dir(demo) != filepath.Clean(os.TempDir()) || !strings.HasPrefix(filepath.Base(demo), "TaskCloud-API-Fixture-") {
			t.Fatal("invalid synthetic demo directory")
		}
		if e := os.Mkdir(demo, 0700); e != nil {
			t.Fatal("demo fixture requires a new directory")
		}
		t.Chdir(demo)
	} else {
		t.Chdir(t.TempDir())
	}
	makeSpace := func(provider, id, name string) *Workspace {
		t.Helper()
		key := legacyWorkspaceID(provider, id)
		s, e := loadWorkspace("data/users/"+key+"/", name)
		if e != nil {
			t.Fatal("test workspace")
		}
		return s
	}
	me := makeSpace("github", "12345", "Fixture")
	host := makeSpace("yandex", "456", "Other")
	foreign := makeSpace("github", "789", "Third")
	me.boards[0].name = "Owned active"
	me.boards = append(me.boards, me.newBoard("Hidden archive", 1))
	me.boards[1].archived = true
	host.boards[0].name = "Shared active"
	host.boards[0].children = []*Board{host.boards[0].newChild("Nested board")}
	foreign.boards[0].name = "Foreign secret"
	share := host.key(0)
	a := &auth{spaces: map[string]*Workspace{me.user(): me, host.user(): host, foreign.user(): foreign}, teams: map[string]team{share: {Members: map[string]member{host.user(): {Name: "Owner", Role: owner}, me.user(): {Name: "Guest", Role: viewer}}}}}
	mux := http.NewServeMux()
	mux.Handle("/oauth2/token", authgrant.NewExchangeHandler(issuer, db))
	api := newResourceAPI(issuer, db, a)
	mux.Handle("/api/v1/projects", api)
	mux.Handle("/api/v1/projects/", api)
	mux.HandleFunc("POST /projects/{project}/tasks/{id}/move", a.board)
	mux.HandleFunc("POST /projects/{project}/columns", a.board)
	mux.HandleFunc("GET /projects/{project}/tasks/{id}", a.board)
	mux.HandleFunc("GET /projects/{project}/boards/{board}/tasks/{id}", a.board)
	a.sessions = map[string]session{"fixture-web": {space: me}}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	vals := url.Values{"grant_type": {exchange}, "resource": {"urn:core:internal"}, "subject_token_type": {access}, "subject_token": {p.AccessToken}, "client_id": {c.ID}, "client_secret": {secret}}
	res, e := srv.Client().PostForm(srv.URL+"/oauth2/token", vals)
	if e != nil {
		t.Fatal("exchange transport")
	}
	defer res.Body.Close()
	var x struct {
		Token string `json:"access_token"`
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&x) != nil || x.Token == "" {
		t.Fatal("exchange failed")
	}
	get := func(token string, status int) map[string]struct {
		Role   string
		Boards []struct{ Name string }
	} {
		t.Helper()
		req, e := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/projects", nil)
		if e != nil {
			t.Fatal("request")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, e := srv.Client().Do(req)
		if e != nil {
			t.Fatal("catalog transport")
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("catalog status %d want %d", resp.StatusCode, status)
		}
		if status != 200 {
			return nil
		}
		var body struct {
			Projects []struct {
				ID, Name, Role string
				Boards         []struct{ Name string }
			}
		}
		if json.NewDecoder(resp.Body).Decode(&body) != nil {
			t.Fatal("bad catalog JSON")
		}
		out := map[string]struct {
			Role   string
			Boards []struct{ Name string }
		}{}
		for _, project := range body.Projects {
			out[project.ID] = struct {
				Role   string
				Boards []struct{ Name string }
			}{project.Role, project.Boards}
		}
		return out
	}
	get("", 401)
	get(p.AccessToken, 401)
	scopeGrant := g
	scopeGrant.Resource = "urn:core:internal"
	scopeGrant.Scopes = []string{"mcp:read:write"}
	wrongScope, e := (authsessions.JWTSigner{Issuer: issuer, Active: keys.Active}).Sign(ctx, scopeGrant, time.Now())
	if e != nil {
		t.Fatal("scope fixture")
	}
	get(wrongScope, 403)
	got := get(x.Token, 200)
	if len(got) != 2 || got[me.key(0)].Role != owner || got[share].Role != viewer || len(got[share].Boards) != 2 || got[share].Boards[1].Name != "Nested board" {
		t.Fatal("wrong project or board visibility")
	}
	testBrowserTokens(t, db, a, c.ID, secret, u.ID)
	testResourceTaskLifecycle(t, srv, x.Token, me, host, foreign)
	py, exe := os.Getenv("TASKCLOUD_TELEGRAM_E2E_PYTHON"), os.Getenv("TASKCLOUD_TEST_MCP_EXE")
	combined := os.Getenv("TASKCLOUD_TEST_COMBINED_E2E") == "yes"
	if combined && (py == "" || exe == "") {
		t.Fatal("combined fixture requires both real executables")
	}
	tgToken := x.Token
	if combined {
		tgClient, _, e := clients.Create(ctx, authclients.Registration{Name: "Separate Telegram QA client", Type: "public", RedirectURIs: []string{"https://telegram.example.test/cb"}, GrantTypes: []string{"authorization_code", "refresh_token"}, AllowedScopes: []string{"core:read:write"}})
		if e != nil || tgClient.ID == c.ID {
			t.Fatal("independent Telegram registration failed")
		}
		_, tgPair, e := sessions.CreatePair(ctx, authsessions.Grant{ClientID: tgClient.ID, UserID: u.ID, Resource: "urn:core:internal", Scopes: []string{"core:read:write"}}, authsessions.JWTSigner{Issuer: issuer, Active: keys.Active})
		if e != nil {
			t.Fatal("independent Telegram session failed")
		}
		tgToken = tgPair.AccessToken
	}

	if py != "" {
		testTelegramRepeat(t, ctx, srv, adapterPath, py, tgToken, u.ID, me)
	}
	if exe != "" {
		testMCPStdio(t, ctx, srv, exe, p.AccessToken, c.ID, secret, me, host, foreign, combined, func(call mcpCall) {
			if combined {
				testClientRoles(t, ctx, srv, a, me, host, py, adapterPath, tgToken, call)
			}
		})
	}
	if combined {
		visitor, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "yandex", IDPUserID: "456", DisplayName: "Reader QA"})
		if e != nil {
			t.Fatal("viewer identity failed")
		}
		_, vp, e := sessions.CreatePair(ctx, authsessions.Grant{ClientID: c.ID, UserID: visitor.ID, Resource: "urn:core:internal", Scopes: []string{"core:read:write"}}, authsessions.JWTSigner{Issuer: issuer, Active: keys.Active})
		if e != nil {
			t.Fatal("viewer session failed")
		}
		a.mu.Lock()
		a.teams[me.key(0)] = team{Members: map[string]member{me.user(): {Name: "Fixture", Role: owner}, host.user(): {Name: "Reader QA", Role: viewer}}}
		a.mu.Unlock()
		read := func(want int) {
			t.Helper()
			r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/projects/"+me.key(0)+"/boards/1/tasks/1", nil)
			r.Header.Set("Authorization", "Bearer "+vp.AccessToken)
			resp, e := srv.Client().Do(r)
			if e != nil {
				t.Fatal("reader request failed")
			}
			defer resp.Body.Close()
			var row map[string]any
			if resp.StatusCode != want || json.NewDecoder(resp.Body).Decode(&row) != nil {
				t.Fatal("incorrect viewer ACL")
			}
			if want == 200 && row["author_id"] != me.user() {
				t.Fatal("incorrect author after MCP edit")
			}
			if want == 404 && (len(row) != 1 || row["error"] != "not_found") {
				t.Fatal("revoked reader data leaked")
			}
		}
		read(200)
		a.mu.Lock()
		delete(a.teams[me.key(0)].Members, host.user())
		a.mu.Unlock()
		read(404)
	}

	if sdk := os.Getenv("TASKCLOUD_E2E_OFFICIAL_SDK_PYTHON"); sdk != "" {
		if !combined {
			t.Fatal("official SDK test requires the combined fixture")
		}
		testOfficialMCP(t, ctx, srv, exe, sdk, adapterPath, p.AccessToken, c.ID, secret, me)
	}
	if python := os.Getenv("TASKCLOUD_TEST_PYTHON"); python != "" {
		run := func(bearer, want string, args ...string) {
			t.Helper()
			argv := append([]string{"-B", adapterPath, srv.URL}, args...)
			command := exec.CommandContext(ctx, python, argv...)
			command.Stdin = strings.NewReader(bearer + "\n")
			command.Env = []string{"PYTHONIOENCODING=utf-8", "SystemRoot=" + os.Getenv("SystemRoot")}
			out, e := command.Output()
			if e != nil || !strings.Contains(string(out), want) || strings.Contains(string(out), bearer) {
				t.Fatal("adapter response mismatch; output redacted")
			}
		}
		run(x.Token, "/boards "+share, "/projects")
		run(x.Token, "Nested board", "/boards", share)
		run(x.Token, "API-updated card", "/tasks", me.key(0), "0")
		run(x.Token, "API-updated card", "/task", me.key(0), "0", "1")
		run(x.Token, "Карточка №1 в колонке 0", "/move", me.key(0), "0", "1", "0")
		run(x.Token, "Карточка №1 в колонке 1", "/move", me.key(0), "0", "1", "1")
		if me.boards[0].tasks[0].Column != 1 {
			t.Fatal("Python adapter move not persisted")
		}
		run(p.AccessToken, "Сессия недействительна", "/projects")
		run(wrongScope, "Нет доступа", "/projects")
		t.Log("Python command adapter: projects, boards, 401 and 403 passed")
	}
	a.mu.Lock()
	delete(a.teams[share].Members, me.user())
	a.mu.Unlock()
	got = get(x.Token, 200)
	if len(got) != 1 || got[me.key(0)].Role != owner {
		t.Fatal("revoked membership visible")
	}
}
