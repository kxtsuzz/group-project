package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Manual, loopback-only, read-only presentation of a synthetic integration fixture.
// Compiled only into the test executable. Production login remains unchanged.
func TestManualResourceDemo(t *testing.T) {
	if os.Getenv("TASKCLOUD_TEST_MANUAL_DEMO") != "yes" {
		t.Skip("manual tester only")
	}
	dir, e := os.Getwd()
	if e != nil || filepath.Dir(dir) != filepath.Clean(os.TempDir()) || !strings.HasPrefix(filepath.Base(dir), "TaskCloud-API-Fixture-") {
		t.Fatal("not a synthetic fixture directory")
	}
	key := legacyWorkspaceID("github", "12345")
	space, e := readWorkspace("data/users/"+key+"/", "Fixture")
	if e != nil || len(space.boards) == 0 || len(space.boards[0].tasks) == 0 {
		t.Fatal("synthetic resource API result missing")
	}
	demoPath := "/projects/" + space.key(0) + "/tasks/1"
	if os.Getenv("TASKCLOUD_TEST_TELEGRAM_DEMO") == "yes" {
		if len(space.boards[0].children) != 1 || len(space.boards[0].children[0].tasks) != 1 || space.boards[0].children[0].tasks[0].Title != telegramCardTitle {
			t.Fatal("verified Telegram fixture missing")
		}
		demoPath = "/projects/" + space.key(0) + "/boards/1/tasks/1"
	}
	a := &auth{spaces: map[string]*Workspace{key: space}, sessions: map[string]session{"fixture-web": {space: space}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /projects/{project}", a.board)
	mux.HandleFunc("GET /projects/{project}/tasks/{id}", a.board)
	mux.HandleFunc("GET /projects/{project}/boards/{board}", a.board)
	mux.HandleFunc("GET /projects/{project}/boards/{board}/tasks/{id}", a.board)
	mux.HandleFunc("GET /board.css", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "board.css") })
	sock, e := net.Listen("tcp4", "127.0.0.2:0")
	if e != nil {
		t.Fatal("loopback unavailable")
	}
	defer sock.Close()
	addr := sock.Addr().String()
	if e := os.WriteFile("fixture-address.txt", []byte("http://"+addr+demoPath), 0600); e != nil {
		t.Fatal("cannot save fixture address")
	}
	server := http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr || r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
		r.Header.Del("Cookie")
		r.AddCookie(&http.Cookie{Name: "session_id", Value: "fixture-web"})
		mux.ServeHTTP(w, r)
	})}
	if e := server.Serve(sock); e != nil && e != http.ErrServerClosed {
		t.Fatal("demo listener failed")
	}
}
