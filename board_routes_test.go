package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBoardProjectAlias(t *testing.T) {
	s := &Workspace{dir: "data/users/fixture/", account: "Fixture", boards: []*Board{{}}}
	for _, suffix := range []string{"", "/boards/1", "/boards/1/tasks/1/files/fixture"} {
		r := httptest.NewRequest("GET", "/projects/0"+suffix+"?view=full", nil)
		r.SetPathValue("project", "0")
		w := httptest.NewRecorder()
		if !redirectProjectAlias(w, r, s) || w.Code != 302 || w.Header().Get("Location") != "/projects/fixture-0"+suffix+"?view=full" {
			t.Fatalf("wrong alias for %q: %d %s", suffix, w.Code, w.Header().Get("Location"))
		}
	}
	for _, method := range []string{"POST", "GET"} {
		s.boards[0].archived = method == "GET"
		r := httptest.NewRequest(method, "/projects/0/boards/1", nil)
		r.SetPathValue("project", "0")
		if redirectProjectAlias(httptest.NewRecorder(), r, s) {
			t.Fatalf("unexpected redirect: method=%s archived=%v", method, s.boards[0].archived)
		}
	}
}
func TestMissingBoardFileNotVisibleToOutsider(t *testing.T) {
	visitor := &Workspace{dir: "data/users/guest/", account: "Guest"}
	a := &auth{sessions: map[string]session{"only-fixture": {space: visitor}}}
	r := httptest.NewRequest("GET", "/projects/owner-0/boards/1/tasks/1/files/fixture", nil)
	for k, v := range map[string]string{"project": "owner-0", "board": "1", "id": "1", "file": "fixture"} {
		r.SetPathValue(k, v)
	}
	r.AddCookie(&http.Cookie{Name: "session_id", Value: "only-fixture"})
	w := httptest.NewRecorder()
	a.download(w, r)
	if w.Code != 404 {
		t.Fatalf("status=%d want 404", w.Code)
	}
}
