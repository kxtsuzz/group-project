package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func workspaceTestDB(t *testing.T) (string, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ns := "tc_workspace_" + hex.EncodeToString([]byte(rand.Text())[:12])
	if strings.HasPrefix(dsn, "postgres") {
		u, e := url.Parse(dsn)
		if e != nil {
			t.Fatal("invalid DSN")
		}
		q := u.Query()
		q.Set("search_path", ns)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + ns
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	open := func() *sql.DB {
		db, e := sql.Open("postgres", dsn)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open()
	if _, e := db.ExecContext(ctx, "CREATE SCHEMA "+ns); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if _, e := db.Exec("DROP TABLE IF EXISTS " + ns + ".taskcloud_workspace_documents," + ns + ".taskcloud_workspace_version; DROP SCHEMA " + ns); e != nil {
			t.Error(e)
		}
	})
	return dsn, db
}
func TestWorkspacePostgres(t *testing.T) {
	dsn, db := workspaceTestDB(t)
	ctx := t.Context()
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, value string) {
		if err := os.WriteFile("data/"+name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("github.json", "private")
	write("board.json", "[{\"ID\":9}]")
	if _, e := importWorkspace(ctx, db, "data", false); e == nil {
		t.Fatal("corrupt board accepted")
	}
	write("board.json", "[]")
	write("projects.json", "[\"QA\"]")
	for _, dry := range []bool{true, false} {
		if n, e := importWorkspace(ctx, db, "data", dry); n != 2 || e != nil {
			t.Fatalf("import %d %v", n, e)
		}
	}
	if _, e := importWorkspace(ctx, db, "data", false); e == nil {
		t.Fatal("repeat import accepted")
	}
	write("projects.json", "invalid")
	oldMux := http.DefaultServeMux
	defer func() { http.DefaultServeMux = oldMux; work = nil }()
	http.DefaultServeMux = http.NewServeMux()
	http.HandleFunc("POST /qa", func(w http.ResponseWriter, r *http.Request) {
		if e := save("data/projects.json", []string{r.URL.Query().Get("name")}); e != nil {
			t.Error(e)
		}
		if r.URL.Query().Has("abort") {
			w.WriteHeader(409)
		}
	})
	http.HandleFunc("GET /qa", func(w http.ResponseWriter, r *http.Request) {})
	type instance struct {
		s *workspaceStore
		a *auth
	}
	x := instance{&workspaceStore{db: db}, &auth{}}
	second, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer second.Close()
	y := instance{&workspaceStore{db: second}, &auth{}}
	request := func(i instance, method, path string, code int, name string) {
		t.Helper()
		work = i.s
		r := httptest.NewRequest(method, baseURL+"/qa"+path, nil)
		w := httptest.NewRecorder()
		work.serve(i.a, w, r)
		if w.Code != code || i.a.spaces["local"].boards[0].name != name {
			t.Fatalf("expected %d / %s, got %d", code, name, w.Code)
		}
	}
	request(x, "GET", "", 200, "QA")
	request(y, "POST", "?name=Two", 200, "QA")
	request(x, "GET", "", 200, "Two")
	request(x, "POST", "?name=Broken&abort", 409, "Two")
	request(y, "GET", "", 200, "Two")
	request(x, "POST", "?name=Three", 200, "Two")
	request(y, "GET", "", 200, "Three")
	if b, _ := os.ReadFile("data/projects.json"); string(b) != "invalid" {
		t.Fatal("legacy files modified")
	}
}

func TestInitEmptyWorkspace(t *testing.T) {
	_, db := workspaceTestDB(t)
	if err := initEmptyWorkspace(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := initEmptyWorkspace(t.Context(), db); err == nil {
		t.Fatal("repeated initialization accepted")
	}
	previous := work
	work = &workspaceStore{db: db}
	defer func() { work = previous }()
	v, err := work.begin(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer work.tx.Rollback()
	ws, err := readWorkspace("data/users/"+strings.Repeat("a", 64)+"/", "Fixture")
	if err != nil || v != 1 || len(ws.boards) != 1 || len(ws.boards[0].tasks) != 0 {
		t.Fatal("invalid starting workspace")
	}
}
