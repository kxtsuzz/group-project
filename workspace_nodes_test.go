package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"kanban/internal/authusers"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// Start an independent copy of the web handlers. Only the identity provider
// lookup is stubbed. No login endpoint or test credential is added to the app.
func TestWorkspaceNode(t *testing.T) {
	if os.Getenv("TC_NODE") != "1" {
		t.Skip("child only")
	}
	db, e := sql.Open("postgres", os.Getenv("TC_NODE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	work = &workspaceStore{db: db}
	opts, e := redis.ParseURL(os.Getenv("TASKCLOUD_TEST_REDIS_URL"))
	if e != nil {
		t.Fatal("redis config")
	}
	cache := redis.NewClient(opts)
	defer cache.Close()
	user := os.Getenv("TC_NODE_USER")
	a := &auth{web: &webOAuth{db: cache, issuer: "https://workspace.test", user: func(_ context.Context, id string) (*authusers.User, error) {
		if id != user {
			return nil, nil
		}
		return &authusers.User{ID: id, IDP: "github", IDPUserID: id, DisplayName: "QA", Active: true}, nil
	}}}
	for _, route := range []string{"GET /projects/{project}", "POST /projects/{project}/tasks", "POST /projects/{project}/tasks/{id}/edit"} {
		http.HandleFunc(route, a.board)
	}
	http.HandleFunc("POST /logout", a.logout)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { work.serve(a, w, r) }))
	defer srv.Close()
	sid := "-"
	if os.Getenv("TC_NODE_LOGIN") == "1" {
		s := webSession{UserID: user, Expires: time.Now().Add(5 * time.Minute).Unix()}
		s.RefreshToken = "fixture"
		w := httptest.NewRecorder()
		if !a.web.saveSession(w, httptest.NewRequest("GET", "/", nil), s) {
			t.Fatal("session creation failed")
		}
		sid = w.Result().Cookies()[0].Value
		defer cache.Del(context.Background(), "session:"+sid)
	}
	fmt.Println(srv.URL, sid)
	io.Copy(io.Discard, os.Stdin)
}

func TestTwoWorkspaceServers(t *testing.T) {
	if os.Getenv("TASKCLOUD_TEST_REDIS_URL") == "" {
		t.Skip("requires test Redis")
	}
	dsn, db := workspaceTestDB(t)
	root := t.TempDir()
	if e := os.WriteFile(filepath.Join(root, "board.json"), []byte("[]"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := importWorkspace(t.Context(), db, root, false); e != nil {
		t.Fatal(e)
	}
	user := randomID()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	start := func(login string) (string, string) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkspaceNode$")
		cmd.Env = append(os.Environ(), "TC_NODE=1", "TC_NODE_USER="+user, "TC_NODE_DSN="+dsn, "TC_NODE_LOGIN="+login)
		input, e := cmd.StdinPipe()
		if e != nil {
			t.Fatal(e)
		}
		output, e := cmd.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		if e = cmd.Start(); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() {
			input.Close()
			io.Copy(io.Discard, output)
			if e := cmd.Wait(); e != nil {
				t.Error(e)
			}
		})
		var addr, sid string
		if _, e = fmt.Fscan(output, &addr, &sid); e != nil || !strings.HasPrefix(addr, "http://127.0.0.1:") {
			t.Fatal("node startup failed")
		}
		return addr, sid
	}
	a, sid := start("1")
	b, _ := start("0")
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	project := "/projects/" + legacyWorkspaceID("github", user) + "-0"
	request := func(t *testing.T, addr, path, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r, e := http.NewRequestWithContext(ctx, method, addr+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Host = "workspace.test"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "session_id", Value: sid})
		res, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		data, e := io.ReadAll(res.Body)
		if e != nil || res.StatusCode != want {
			t.Fatalf("%s %s got %d want %d", method, path, res.StatusCode, want)
		}
		return string(data)
	}
	request(t, b, project, "", 200)
	request(t, a, project+"/tasks", "title=CreatedOnA&column=0", 303)
	if !strings.Contains(request(t, b, project, "", 200), "CreatedOnA") {
		t.Fatal("B missed A create")
	}
	request(t, b, project+"/tasks/1/edit", "title=EditedOnB&column=1", 303)
	if !strings.Contains(request(t, a, project, "", 200), "EditedOnB") {
		t.Fatal("A missed B edit")
	}
	const total = 12
	name := func(i int) string { return fmt.Sprintf("Concurrent-%02d", i) }
	nodes := []string{a, b}
	t.Run("concurrent", func(t *testing.T) {
		for i := range total {
			t.Run(name(i), func(t *testing.T) {
				t.Parallel()
				request(t, nodes[i%2], project+"/tasks", "title="+name(i)+"&column=0", 303)
			})
		}
	})
	for _, addr := range nodes {
		html := request(t, addr, project, "", 200)
		for i := range total {
			if !strings.Contains(html, name(i)) {
				t.Fatalf("missing %s after concurrent writes", name(i))
			}
		}
	}
	var raw []byte
	key := "data/users/" + legacyWorkspaceID("github", user) + "/board.json"
	if err := db.QueryRowContext(ctx, "SELECT body FROM taskcloud_workspace_documents WHERE key=$1", key).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var cards []Task
	if json.Unmarshal(raw, &cards) != nil || len(cards) != total+1 || cards[0].Title != "EditedOnB" {
		t.Fatal("unexpected persisted cards")
	}
	seen := map[string]bool{}
	for i, card := range cards {
		if card.ID != i+1 || seen[card.Title] {
			t.Fatal("duplicate title or invalid saved ID")
		}
		seen[card.Title] = true
	}
	request(t, b, "/logout", "logout=1", 302)
	request(t, a, project, "", 302)
	request(t, a, project+"/tasks", "title=Denied&column=0", 302)
}
