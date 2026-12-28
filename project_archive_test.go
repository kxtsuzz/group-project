package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProjectArchiveLifecycle(t *testing.T) {
	t.Chdir(t.TempDir())
	load := func(id string) *Workspace {
		t.Helper()
		s, e := loadWorkspace("data/users/"+id+"/", id)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	alice, bob, carol := load("alice"), load("bob"), load("carol")
	const name = "Archive fixture"
	for _, w := range []*Workspace{alice, carol} {
		if e := save(w.dir+"projects.json", []string{name}); e != nil {
			t.Fatal(e)
		}
	}
	if err := save(alice.dir+"projects.json", []string{name, "Still active"}); err != nil {
		t.Fatal(err)
	}
	alice, carol = load("alice"), load("carol")
	key := alice.key(0)
	path := "/projects/" + key
	b := alice.boards[0]
	if e := save(b.path, []Task{{ID: 1, Title: "Card fixture", Column: 0, Files: []Attachment{{ID: "f", Name: "f.txt", Size: 5}}}}); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(b.path+".files", 0700); e != nil {
		t.Fatal(e)
	}
	file := b.path + ".files/f"
	if e := os.WriteFile(file, []byte("bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	desc := b.path + ".description.json"
	if e := save(desc, "Description fixture"); e != nil {
		t.Fatal(e)
	}
	files := map[string][]byte{}
	for _, p := range []string{file, b.path, desc} {
		v, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		files[p] = v
	}
	alice = load("alice")
	a := &auth{spaces: map[string]*Workspace{"alice": alice, "bob": bob, "carol": carol}, sessions: map[string]session{"alice": {space: alice}, "bob": {space: bob}, "carol": {space: carol}}, teams: map[string]team{key: {Name: name, Members: map[string]member{"alice": {Name: "Alice", Role: owner}, "bob": {Name: "Bob", Role: admin}}, Links: map[string]invitation{digest("fixture"): {Issuer: "alice", Role: editor, Expires: time.Now().Add(time.Hour)}}}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /projects", a.projectHome)
	for _, r := range []string{"POST /projects", "GET /projects/{project}", "POST /projects/{project}/archive", "GET /projects/{project}/team", "POST /projects/{project}/tasks/{id}/edit"} {
		mux.HandleFunc(r, a.board)
	}
	mux.HandleFunc("GET /projects/{project}/tasks/{id}/files/{file}", a.download)
	mux.HandleFunc("/join/{token}", a.join)
	req := func(method, path, id, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if id != "" {
			r.AddCookie(&http.Cookie{Name: "session_id", Value: id})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	confirm := "selected_id=" + key + "&confirm=archive"
	archive := path + "/archive"
	choices := func(w *httptest.ResponseRecorder, ids ...string) {
		t.Helper()
		h := w.Body.String()
		at := strings.Index(h, `<dialog id="archive-project"`)
		if w.Code != 200 || at < 0 {
			t.Fatalf("missing project chooser: status=%d", w.Code)
		}
		h = h[at:]
		end := strings.Index(h, "</select>")
		if end < 0 {
			t.Fatal("missing chooser end")
		}
		h = h[:end]
		for _, id := range []string{"alice-0", "alice-1", "bob-0", "carol-0"} {
			want := false
			for _, v := range ids {
				if v == id {
					want = true
				}
			}
			if strings.Contains(h, `value="`+id+`"`) != want {
				t.Fatalf("wrong selectable ID: %s, want %t", id, want)
			}
		}
	}
	for _, lang := range []string{"ru", "en"} {
		alice.prefs.Language = lang
		bob.prefs.Language = lang
		for _, role := range []string{admin, editor, viewer} {
			a.teams[key].Members["bob"] = member{Name: "Bob", Role: role}
			choices(req("GET", path, "bob", ""), "bob-0")
			if w := req("POST", archive, "bob", confirm); w.Code != 403 {
				t.Fatalf("archive as %s: %d", role, w.Code)
			}
		}
		choices(req("GET", path, "alice", ""), "alice-0", "alice-1")
	}
	for _, body := range []string{"", "confirm_name=Archive+fixture", "selected_id=alice-0", "confirm=archive", "selected_id=alice-1&confirm=archive", confirm + "&selected_id=alice-0", confirm + "&confirm=archive", confirm + "&extra=x", "selected_id=alice-0&confirm=no"} {
		if w := req("POST", archive, "alice", body); w.Code != 400 {
			t.Fatalf("bad confirmation: %d", w.Code)
		}
	}
	if w := req("GET", archive, "alice", ""); w.Code < 400 {
		t.Fatal("GET performed archive")
	}
	if w := req("POST", archive, "carol", confirm); w.Code != 403 {
		t.Fatal("other owner allowed")
	}
	if w := req("GET", path, "alice", ""); w.Code != 200 {
		t.Fatal("project changed before confirmation")
	}
	choices(req("GET", "/projects/alice-1", "alice", ""), "alice-0", "alice-1")
	download := path + "/tasks/1/files/f"
	if w := req("GET", download, "alice", ""); w.Code != 200 || w.Body.String() != "bytes" {
		t.Fatal("fixture attachment unreachable")
	}
	if w := req("POST", archive, "alice", confirm); w.Code != 303 || w.Header().Get("Location") != "/projects" {
		t.Fatalf("archive response: %d %q", w.Code, w.Header().Get("Location"))
	}
	alice = load("alice")
	a.spaces["alice"] = alice
	a.sessions["alice"] = session{space: alice}
	for _, method := range []string{"GET", "POST"} {
		a.spaces["alice"] = nil
		w := req(method, "/join/fixture", "", "")
		if w.Code != 410 {
			t.Fatalf("cold anonymous invitation: %s %d", method, w.Code)
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == "join_pending" {
				t.Fatal("archived invitation issued pending cookie")
			}
		}
	}
	a.spaces["alice"] = nil
	if _, ok := a.projects(bob)[key]; ok {
		t.Fatal("cold shared list contains archived board")
	}
	wHome := req("GET", "/projects", "bob", "")
	if wHome.Code != 302 || wHome.Header().Get("Location") != "/projects/bob-0" {
		t.Fatal("participant home selected archived shared project")
	}
	a.spaces["alice"] = alice
	for _, tc := range []struct{ m, p, id string }{{"GET", path, "alice"}, {"GET", path + "/team", "bob"}, {"POST", path + "/tasks/1/edit", "alice"}, {"GET", download, "bob"}, {"GET", "/join/fixture", "carol"}, {"POST", "/join/fixture", "carol"}} {
		if w := req(tc.m, tc.p, tc.id, ""); w.Code < 400 {
			t.Fatalf("archived route %s %s returned %d", tc.m, tc.p, w.Code)
		}
	}
	if _, ok := a.teams[key].Members["carol"]; ok {
		t.Fatal("old invitation accepted")
	}
	for p, v := range files {
		got, e := os.ReadFile(p)
		if e != nil || !bytes.Equal(got, v) {
			t.Fatal("archive modified preserved fixture file")
		}
	}
	if w := req("GET", "/projects/alice-1", "alice", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Still active") || strings.Contains(w.Body.String(), name) {
		t.Fatal("surviving board renumbered or archived project still listed")
	}
	if w := req("POST", "/projects/alice-1/archive", "alice", "selected_id=alice-1&confirm=archive"); w.Code != 303 {
		t.Fatal("could not archive last project")
	}
	if w := req("GET", "/projects", "alice", ""); w.Code != 200 || strings.Contains(w.Body.String(), name) {
		t.Fatal("last archive did not yield empty projects page")
	}
	a.teams["carol-0"] = team{Name: name, Members: map[string]member{"carol": {Name: "Carol", Role: owner}, "alice": {Name: "Alice", Role: viewer}}}
	if w := req("GET", "/projects", "alice", ""); w.Code != 302 || w.Header().Get("Location") != "/projects/carol-0" {
		t.Fatal("active shared project should open when no active owned boards remain")
	}
	if w := req("GET", "/projects/carol-0", "alice", ""); w.Code != 200 || strings.Contains(w.Body.String(), `name="selected_id"`) {
		t.Fatal("ownerless shared view offered archive target")
	}
	if w := req("GET", "/projects/carol-0", "carol", ""); w.Code != 200 {
		t.Fatal("other owner's project affected")
	}
	if w := req("POST", "/projects", "alice", "name="+url.QueryEscape(name)); w.Code != 303 {
		t.Fatal("could not recreate archived name")
	}
	if w := req("GET", "/projects/alice-2", "alice", ""); w.Code != 200 || !strings.Contains(w.Body.String(), name) {
		t.Fatal("new project missing at new ID")
	}
	if w := req("GET", path, "alice", ""); w.Code < 400 {
		t.Fatal("archived identifier reused")
	}
}

func TestProjectArchiveWriteFailure(t *testing.T) {
	w, err := loadWorkspace(t.TempDir()+"/", "")
	if err != nil {
		t.Fatal(err)
	}
	b := w.boards[0]
	if err = os.Mkdir(b.path+".archived.json.tmp", 0700); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/projects/0/archive", strings.NewReader(url.Values{"selected_id": {"0"}, "confirm": {"archive"}}.Encode()))
	r.SetPathValue("project", "0")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res := httptest.NewRecorder()
	if b.archiveProject(res, r) || b.archived || res.Code != 500 {
		t.Fatal("failed marker write changed live board")
	}
	reloaded, err := loadWorkspace(w.dir, "")
	if err != nil || reloaded.boards[0].archived {
		t.Fatal("failed marker write changed persisted board")
	}
}
