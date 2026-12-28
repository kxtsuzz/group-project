package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCatalogListsOnlyAccessibleActiveProjects(t *testing.T) {
	t.Chdir(t.TempDir())
	space := func(id string) *Workspace {
		s, e := loadWorkspace("data/users/"+id+"/", id)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	alice, bob, other := space("alice"), space("bob"), space("other")
	alice.boards[0].name = "Shared active"
	alice.boards[0].description = "shared description"
	alice.boards[0].children = []*Board{alice.boards[0].newChild("Nested")}
	bob.boards[0].name = "Owned active"
	bob.boards = append(bob.boards, bob.newBoard("Hidden archive", 1))
	bob.boards[1].archived = true
	other.boards[0].name = "Foreign secret"
	key := alice.key(0)
	a := auth{spaces: map[string]*Workspace{"bob": bob, "alice": alice, "other": other}, sessions: map[string]session{"test": {space: bob}}, teams: map[string]team{key: {Members: map[string]member{"alice": {"Alice", owner}, "bob": {"Bob", viewer}}}}}
	get := func(sid string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/projects/catalog", nil)
		r.AddCookie(&http.Cookie{Name: "session_id", Value: sid})
		w := httptest.NewRecorder()
		a.projectCatalog(w, r)
		return w
	}
	w := get("test")
	body := w.Body.String()
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code)
	}
	for _, want := range []string{"Owned active", "Shared active", "shared description", "Nested", "/projects/" + key + "/boards/1", "/projects/" + bob.key(0)} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"Foreign secret", "Hidden archive"} {
		if strings.Contains(body, bad) {
			t.Errorf("exposed %q", bad)
		}
	}
	if got := get("expired"); got.Code != 303 || got.Header().Get("Location") != "/login" {
		t.Fatal("expired session", got.Code)
	}
	bob.boards[0].archived = true
	alice.boards[0].archived = true
	body = get("test").Body.String()
	if strings.Contains(body, "Shared active") || strings.Contains(body, "Owned active") || !strings.Contains(body, "/projects") {
		t.Fatal("empty catalog did not retain creation without stale projects")
	}
}
