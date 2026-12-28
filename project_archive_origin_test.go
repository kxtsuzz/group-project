package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestArchiveFormOrigin(t *testing.T) {
	t.Chdir(t.TempDir())
	s, err := loadWorkspace("data/users/fixture/", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	key := s.key(0)
	b := s.boards[0]
	a := &auth{sessions: map[string]session{"test-session": {space: s}}, spaces: map[string]*Workspace{"fixture": s}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{project}/archive", a.board)
	handler := http.NewCrossOriginProtection().Handler(mux)
	submit := func(origin string) int {
		form := url.Values{"selected_id": {key}, "confirm": {"archive"}}
		req := httptest.NewRequest(http.MethodPost, "http://taskcloud.test/projects/"+key+"/archive", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.AddCookie(&http.Cookie{Name: "session_id", Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	if got := submit("http://other.test"); got != http.StatusForbidden {
		t.Fatalf("foreign origin: got %d", got)
	}
	if _, err := os.Stat(b.path + ".archived.json"); !os.IsNotExist(err) || b.archived {
		t.Fatalf("foreign POST changed archive state: archived=%v stat=%v", b.archived, err)
	}
	if got := submit("http://taskcloud.test"); got != http.StatusSeeOther {
		t.Fatalf("same origin: got %d", got)
	}
	if _, err := os.Stat(b.path + ".archived.json"); err != nil || !b.archived {
		t.Fatalf("same-origin POST did not persist archive: archived=%v stat=%v", b.archived, err)
	}
}
