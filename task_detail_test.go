package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestViewerTaskDetail(t *testing.T) {
	t.Chdir(t.TempDir())
	space := func(id string) *Workspace {
		s, e := loadWorkspace("data/users/"+id+"/", id)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	alice, bob, chris := space("alice"), space("bob"), space("chris")
	b := alice.boards[0]
	key := alice.key(0)
	b.tasks = []Task{{ID: 1, Title: "Primary only", Column: 0}}
	child := b.newChild("Secondary")
	b.children = []*Board{child}
	child.tasks = []Task{{ID: 1, Title: "Viewer detail", Description: "Detailed text", Column: 0, Position: 2}, {ID: 2, Title: "Earlier", Column: 0, Position: 1}, {ID: 3, Title: "Archived detail", Column: 0, Archived: true}}
	a := auth{teams: map[string]team{key: {Members: map[string]member{"alice": {"Alice", owner}, "bob": {"Bob", viewer}}}}, spaces: map[string]*Workspace{"alice": alice, "bob": bob, "chris": chris}, sessions: map[string]session{"bob": {space: bob}, "chris": {space: chris}}}
	mux := http.NewServeMux()
	for _, prefix := range []string{"/projects/{project}", "/projects/{project}/boards/{board}"} {
		mux.HandleFunc("GET "+prefix+"/tasks/{id}", a.board)
	}
	get := func(path, user string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "session_id", Value: user})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	base := "/projects/" + key + "/boards/1/tasks/"
	ok := get(base+"1", "bob")
	if ok.Code != 200 || !strings.Contains(ok.Body.String(), "Viewer detail") || !strings.Contains(ok.Body.String(), "Detailed text") || strings.Contains(ok.Body.String(), "Primary only") || ok.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("nested detail not readable or not isolated", ok.Code)
	}
	for _, id := range []string{"01", "0", "3", "4"} {
		if w := get(base+id, "bob"); w.Code != 404 || strings.Contains(w.Body.String(), "Archived detail") {
			t.Fatal("invalid detail", id, w.Code)
		}
	}
	if w := get(base+"1", "chris"); w.Code != 403 || strings.Contains(w.Body.String(), "Viewer detail") {
		t.Fatal("foreign project detail", w.Code)
	}
	if w := get("/projects/"+key+"/tasks/1", "bob"); w.Code != 200 || !strings.Contains(w.Body.String(), "Primary only") {
		t.Fatal("primary lookup", w.Code)
	}
	v, valid := child.detailFor("1", bob.ui(), permissions(viewer), "base", "title", "project", nil)
	if !valid || v.Position != 2 || v.Rights.Edit {
		t.Fatal("viewer role or slot incorrect")
	}
	if _, e := os.Stat(child.path); !os.IsNotExist(e) {
		t.Fatal("GET wrote board content")
	}
}
