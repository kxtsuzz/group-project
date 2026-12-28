package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestProjectDescriptionRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	const dir = "data/users/alice/"
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"projects.json", []byte(`["Legacy"]`), 0600); err != nil {
		t.Fatal(err)
	}
	load := func(id string) *Workspace {
		t.Helper()
		w, e := loadWorkspace("data/users/"+id+"/", id)
		if e != nil {
			t.Fatal(e)
		}
		return w
	}
	// Reopen from disk between requests so stale cached values cannot hide a failed save.
	request := func(method, path, actor, role, body string) *httptest.ResponseRecorder {
		t.Helper()
		alice := load("alice")
		bob := load("bob")
		a := &auth{spaces: map[string]*Workspace{"alice": alice, "bob": bob}, sessions: map[string]session{"alice": {space: alice}, "bob": {space: bob}}, teams: map[string]team{}}
		for i := range alice.boards {
			a.teams[alice.key(i)] = team{Name: alice.boards[i].name, Members: map[string]member{"alice": {Name: "Alice", Role: owner}, "bob": {Name: "Bob", Role: role}}}
		}
		mux := http.NewServeMux()
		for _, p := range []string{"POST /projects", "POST /projects/{project}/description", "GET /projects/{project}"} {
			mux.HandleFunc(p, a.board)
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "session_id", Value: actor})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	create := func(name, desc string) int {
		return request("POST", "/projects", "alice", owner, url.Values{"name": {name}, "description": {desc}}.Encode()).Code
	}
	board := func(i int) string {
		t.Helper()
		w := request("GET", "/projects/alice-"+strconv.Itoa(i), "bob", viewer, "")
		if w.Code != 200 {
			t.Fatalf("board: %d", w.Code)
		}
		return w.Body.String()
	}
	const original = "Собрать прототип 🧪\n第二行"
	const other = "A separate project note"
	if !strings.Contains(board(0), "Legacy") {
		t.Fatal("legacy project name missing")
	}
	if create("Demo", original) != 303 || create("Another", other) != 303 || create("DEMO", "overwrite sentinel") != 303 {
		t.Fatal("creation must redirect")
	}
	if len(load("alice").boards) != 3 || !strings.Contains(board(1), original) || strings.Contains(board(1), "overwrite sentinel") || strings.Contains(board(0), original) || !strings.Contains(board(2), other) {
		t.Fatal("description or duplicate project isolation failed")
	}
	update := func(actor, role, desc string) int {
		return request("POST", "/projects/alice-1/description", actor, role, url.Values{"description": {desc}}.Encode()).Code
	}
	for _, tc := range []struct {
		actor, role string
		want        bool
	}{{"alice", owner, true}, {"bob", admin, true}, {"bob", editor, false}, {"bob", viewer, false}} {
		resp := request("GET", "/projects/alice-1", tc.actor, tc.role, "")
		if resp.Code != 200 || !strings.Contains(resp.Body.String(), original) || strings.Contains(resp.Body.String(), `id="edit-project-description"`) != tc.want {
			t.Fatalf("incorrect description visibility or editor control for role %s", tc.role)
		}
	}
	emojis := strings.Repeat("😀", 998)
	boundary := "  " + emojis + "\r\nZ  "
	normalized := emojis + "\nZ"
	if update("alice", owner, boundary) != 303 || !strings.Contains(board(1), normalized) {
		t.Fatal("expected trimmed, LF-normalized 1000-code-point description")
	}
	if status := update("alice", owner, "  "+emojis+"\r\nZX  "); status != 400 && status != 413 {
		t.Fatalf("overlimit text: status %d", status)
	}
	if !strings.Contains(board(1), normalized) {
		t.Fatal("rejected edit changed saved normalized description")
	}
	const ownerText = "owner revision"
	limit := strings.Repeat("猫", 1000)
	if update("alice", owner, ownerText) != 303 || !strings.Contains(board(1), ownerText) {
		t.Fatal("owner update did not persist")
	}
	if update("bob", admin, limit) != 303 || !strings.Contains(board(1), limit) {
		t.Fatal("admin update or 1000-rune boundary failed")
	}
	for _, role := range []string{editor, viewer} {
		if update("bob", role, "unauthorized revision") != 403 || !strings.Contains(board(1), limit) {
			t.Fatal("role should not modify description")
		}
	}
	for _, body := range []string{url.Values{"description": {limit + "猫"}}.Encode(), "description=%ZZ", "description=" + strings.Repeat("x", 1<<20)} {
		w := request("POST", "/projects/alice-1/description", "alice", owner, body)
		if (w.Code != 400 && w.Code != 413) || !strings.Contains(board(1), limit) {
			t.Fatalf("invalid edit: status %d", w.Code)
		}
	}
	if status := create("Invalid", limit+"猫"); (status != 400 && status != 413) || len(load("alice").boards) != 3 {
		t.Fatal("invalid creation persisted")
	}
	if update("alice", owner, "") != 303 || strings.Contains(board(1), limit) || !strings.Contains(board(2), other) {
		t.Fatal("clearing description changed wrong board or failed")
	}
}
