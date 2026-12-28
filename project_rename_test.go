package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestProjectRenamePreservesProjectKeyAndSharedName(t *testing.T) {
	t.Chdir(t.TempDir())
	ownerSpace, err := loadWorkspace("data/users/alice/", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := loadWorkspace("data/users/bob/", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	key := ownerSpace.key(0)
	a := auth{teams: map[string]team{key: {Name: "outdated", Members: map[string]member{"alice": {"Alice", owner}, "bob": {"Bob", editor}}}}, sessions: map[string]session{"test": {space: bob}}, spaces: map[string]*Workspace{"alice": ownerSpace, "bob": bob}}
	rename := func(name string) int {
		r := httptest.NewRequest("POST", "/projects/"+key+"/rename", strings.NewReader(url.Values{"name": {name}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "session_id", Value: "test"})
		r.SetPathValue("project", key)
		w := httptest.NewRecorder()
		a.board(w, r)
		return w.Code
	}
	if got := rename("Updated"); got != 403 {
		t.Fatal("editor", got)
	}
	a.teams[key].Members["bob"] = member{"Bob", admin}
	if got := rename("Updated"); got != 303 {
		t.Fatal("admin", got)
	}
	fresh, err := loadWorkspace("data/users/alice/", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	a.spaces["alice"] = fresh
	target, idx, team := a.resolve(bob, key)
	if target != fresh || idx != 0 || team.Name != "Updated" || !strings.HasPrefix(a.projects(bob)[key], "Updated") {
		t.Fatal("rename lost key or stale shared name")
	}
	if err := os.Mkdir(fresh.dir+"projects.json.tmp", 0700); err != nil {
		t.Fatal(err)
	}
	if got := rename("Rejected"); got != 500 || fresh.boards[0].name != "Updated" {
		t.Fatal("failed save changed name", got)
	}
}
