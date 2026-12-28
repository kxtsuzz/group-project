package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"kanban/internal/pgcore"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const demoIssuer = "https://pgcore.fixture.invalid"
const demoView = "/pg/projects/demo/boards/0"
const demoAPI = "/api/pg/v1/projects/demo/boards/0/tasks"

// Explicit opt-in, test binary only. Restricted to a fresh local demonstration database.
// Each process opens its own PostgreSQL connection pool. No application DSN fallback.
func TestManualPGCoreProcess(t *testing.T) {
	mode := os.Getenv("TASKCLOUD_PG_FIXTURE_MODE")
	if mode == "" {
		t.Skip("manual separate-process demonstration")
	}
	wd, e := os.Getwd()
	if e != nil || !strings.HasPrefix(filepath.Base(wd), "pgcore-demo-") {
		t.Fatal("invalid fixture directory")
	}
	raw := os.Getenv("TASKCLOUD_PG_FIXTURE_DSN")
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "postgresql" || u.Hostname() != "127.0.0.1" || u.Path != "/taskcloud_pgcore_demo" {
		t.Fatal("dedicated local test DB required")
	}
	db, e := sql.Open("postgres", raw)
	if e != nil {
		t.Fatal("connect")
	}
	defer db.Close()
	ctx := context.Background()
	var database string
	if db.QueryRow("select current_database()").Scan(&database) != nil || database != "taskcloud_pgcore_demo" {
		t.Fatal("unexpected DB")
	}
	keys := authkeys.Store{DB: db}
	users := authusers.Store{DB: db}
	store := pgcore.Store{DB: db}
	if mode == "seed" {
		for _, fn := range []func(context.Context) error{keys.Initialize, users.Initialize, store.Initialize} {
			if fn(ctx) != nil {
				t.Fatal("init failed")
			}
		}
	}
	identity := func(id string) string {
		v, e := users.ResolveVerified(ctx, authusers.Identity{IDP: "github", IDPUserID: id, DisplayName: "Synthetic " + id})
		if e != nil {
			t.Fatal("user setup")
		}
		return v.ID
	}
	writer, viewer := identity("101"), identity("102")
	token := func(id string) string {
		v, e := (authsessions.JWTSigner{Issuer: demoIssuer, Active: keys.Active}).Sign(ctx, authsessions.Grant{ClientID: "fixture-client", UserID: id, Resource: "urn:core:internal", Scopes: []string{"core:read:write"}}, time.Now().UTC())
		if e != nil {
			t.Fatal("sign failed")
		}
		return v
	}
	if mode == "seed" {
		tx, e := db.Begin()
		if e != nil {
			t.Fatal("seed transaction")
		}
		defer tx.Rollback()
		for _, q := range []string{"INSERT INTO pgcore_projects VALUES ('demo','TaskCloud SQL demo')", "INSERT INTO pgcore_boards VALUES ('demo',0,'Two-process board')", "INSERT INTO pgcore_columns VALUES ('demo',0,0,'To do'),('demo',0,1,'In progress')"} {
			if _, e = tx.Exec(q); e != nil {
				t.Fatal("fresh empty fixture required")
			}
		}
		if _, e = tx.Exec("INSERT INTO pgcore_members VALUES ('demo',$1,'owner'),('demo',$2,'viewer')", writer, viewer); e != nil || tx.Commit() != nil {
			t.Fatal("seed ACL")
		}
		return
	}
	if mode == "A" || mode == "B" {
		real := newPGCoreHTTP(demoIssuer, keys, users, store)
		sock, e := net.Listen("tcp4", "127.0.0.2:0")
		if e != nil {
			t.Fatal("listen")
		}
		defer sock.Close()
		addr := sock.Addr().String()
		if e = os.WriteFile("address-"+mode+".txt", []byte("http://"+addr), 0600); e != nil {
			t.Fatal("address record")
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != addr {
				http.NotFound(w, r)
				return
			}
			if mode == "B" {
				if r.Method != "GET" {
					w.WriteHeader(405)
					return
				}
				if r.URL.Path == "/demo-board" {
					jwt, e := (authsessions.JWTSigner{Issuer: demoIssuer, Active: keys.Active}).Sign(r.Context(), authsessions.Grant{ClientID: "fixture-client", UserID: viewer, Resource: "urn:core:internal", Scopes: []string{"core:read:write"}}, time.Now())
					if e != nil {
						w.WriteHeader(503)
						return
					}
					r = r.Clone(r.Context())
					r.Header.Set("Authorization", "Bearer "+jwt)
					r.URL.Path = demoView
				}
			}
			real.ServeHTTP(w, r)
		})
		srv := http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
		if e = srv.Serve(sock); e != nil && e != http.ErrServerClosed {
			t.Fatal("serve")
		}
		return
	}
	if mode != "verify" {
		t.Fatal("unknown fixture role")
	}
	addr := func(role string) string {
		b, e := os.ReadFile("address-" + role + ".txt")
		if e != nil || !strings.HasPrefix(string(b), "http://127.0.0.2:") {
			t.Fatal("fixture address")
		}
		return string(b)
	}
	A, B := addr("A"), addr("B")
	if A == B {
		t.Fatal("separate listeners required")
	}
	call := func(method, path, body, jwt string, status int) string {
		t.Helper()
		r, e := http.NewRequest(method, path, strings.NewReader(body))
		if e != nil {
			t.Fatal("request")
		}
		r.Header.Set("Authorization", "Bearer "+jwt)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		c := http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 5 * time.Second}
		res, e := c.Do(r)
		if e != nil {
			t.Fatal("HTTP transport")
		}
		defer res.Body.Close()
		b, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if e != nil || res.StatusCode != status {
			t.Fatalf("%s: status %d want %d", method, res.StatusCode, status)
		}
		return string(b)
	}
	wv, vv := token(writer), token(viewer)
	const title = "Created on A, visible on B"
	body := call("POST", A+demoAPI, fmt.Sprintf("{\"title\":%q,\"column\":0}", title), wv, 201)
	if !strings.Contains(body, title) {
		t.Fatal("create response")
	}
	html := call("GET", B+demoView, "", vv, 200)
	if !strings.Contains(html, title) {
		t.Fatal("separate Web instance did not see creation")
	}
	call("POST", A+demoAPI+"/1/move", "{\"column\":1}", wv, 200)
	call("POST", A+demoAPI+"/1/move", "{\"column\":0}", vv, 403)
	if _, e = db.Exec("DELETE FROM pgcore_members WHERE project_id='demo' AND user_id=$1 AND role='viewer'", viewer); e != nil {
		t.Fatal("fixture revoke failed")
	}
	r, e := http.NewRequest("GET", B+demoView, nil)
	if e != nil {
		t.Fatal("request")
	}
	r.Header.Set("Authorization", "Bearer "+vv)
	client := http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 5 * time.Second}
	resp, e := client.Do(r)
	if e != nil {
		t.Fatal("revoked GET")
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if (resp.StatusCode != 403 && resp.StatusCode != 404) || strings.Contains(string(b), title) {
		t.Fatal("access remained after revocation")
	}
	t.Log("B after membership revoked:", strconv.Itoa(resp.StatusCode))
	if _, e = db.Exec("INSERT INTO pgcore_members VALUES ('demo',$1,'viewer')", viewer); e != nil {
		t.Fatal("restore synthetic viewer")
	}
	html = call("GET", B+demoView, "", vv, 200)
	if !strings.Contains(html, title) {
		t.Fatal("restored fixture missing")
	}
}
