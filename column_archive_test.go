package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"

	"strings"
	"testing"
)

func TestColumnArchiveLifecycle(t *testing.T) {
	t.Chdir(t.TempDir())
	load := func(id string) *Workspace {
		t.Helper()
		s, e := loadWorkspace("data/users/"+id+"/", id)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	alice, bob, eve := load("alice"), load("bob"), load("eve")
	key := alice.key(0)
	p := "/projects/" + key
	a := &auth{spaces: map[string]*Workspace{"alice": alice, "bob": bob, "eve": eve}, sessions: map[string]session{"alice": {space: alice}, "bob": {space: bob}, "eve": {space: eve}}, teams: map[string]team{key: {Name: "fixture", Members: map[string]member{"alice": {Name: "Alice", Role: owner}, "bob": {Name: "Bob", Role: admin}}}}}
	mux := http.NewServeMux()
	for _, base := range []string{"/projects/{project}", "/projects/{project}/boards/{board}"} {
		mux.HandleFunc("GET "+base, a.board)
		mux.HandleFunc("GET "+base+"/columns/archived", a.board)
		for _, tail := range []string{"/columns/{column}/archive", "/columns/{column}/restore", "/tasks/{id}/restore", "/tasks", "/columns", "/columns/order", "/tasks/{id}/edit", "/tasks/{id}/move"} {
			mux.HandleFunc("POST "+base+tail, a.board)
		}
		mux.HandleFunc("GET "+base+"/tasks/{id}/files/{file}", a.download)
	}
	mux.HandleFunc("POST /projects/{project}/boards", a.board)
	mux.HandleFunc("POST /projects/{project}/archive", a.board)
	call := func(method, path, user, ct string, r io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, r)
		req.AddCookie(&http.Cookie{Name: "session_id", Value: user})
		req.Header.Set("Content-Type", ct)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	post := func(path, user, form string) *httptest.ResponseRecorder {
		return call("POST", path, user, "application/x-www-form-urlencoded", strings.NewReader(form))
	}
	get := func(path, user string) *httptest.ResponseRecorder { return call("GET", path, user, "", nil) }
	check := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("status=%d want %d", w.Code, code)
		}
	}
	one := p + "/boards/1"
	check(post(p+"/boards", "alice", "name=Other"), 303)
	child, _, _ := alice.boards[0].boardByPath("1")
	names := []string{"Open", "Busy", "Done", "ReserveName", "Unoccupied", ""}
	for _, b := range []*Board{child, alice.boards[0]} {
		if e := save(b.path+".columns.json", names); e != nil {
			t.Fatal(e)
		}
	}
	if e := save(child.path, []Task{{ID: 1, Title: "Active", Column: 1}, {ID: 2, Title: "Old", Column: 3, Archived: true}}); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(child.path)
	if e != nil {
		t.Fatal(e)
	}
	reload := func() { alice = load("alice"); a.spaces["alice"] = alice; a.sessions["alice"] = session{space: alice} }
	reload()
	list := one + "/columns/archived"
	archive := one + "/columns/3/archive"
	restore := one + "/columns/3/restore"
	for _, role := range []string{viewer, editor} {
		a.teams[key].Members["bob"] = member{Name: "Bob", Role: role}
		check(get(list, "bob"), 200)
		check(post(archive, "bob", "confirm=archive"), 403)
		check(post(one+"/columns", "bob", "id=3&action=delete"), 403)
	}
	check(get(list, "eve"), 403)
	check(post(archive, "eve", "confirm=archive"), 403)
	a.teams[key].Members["bob"] = member{Name: "Bob", Role: admin}
	check(post(one+"/columns/1/archive", "bob", "confirm=archive"), 409)
	check(post(one+"/columns/2/archive", "alice", "confirm=archive"), 409)
	check(post(one+"/columns/5/restore", "alice", ""), 404)
	check(post(archive, "alice", ""), 400)
	check(post(archive, "bob", "confirm=archive"), 303)
	reload()
	assertHidden := func() {
		t.Helper()
		w := get(one, "alice")
		check(w, 200)
		if strings.Contains(w.Body.String(), `id="column-3"`) || strings.Contains(w.Body.String(), "ReserveName") {
			t.Fatal("archived column still selectable")
		}
		w = get(list, "bob")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "ReserveName") {
			t.Fatal("archived column missing")
		}
	}
	assertHidden()
	if !strings.Contains(get(p, "alice").Body.String(), `id="column-3"`) || strings.Contains(get(p+"/columns/archived", "alice").Body.String(), "ReserveName") {
		t.Fatal("archive crossed boards")
	}
	for _, tc := range []struct{ tail, body string }{{"/columns", "name=ReserveName"}, {"/columns", "id=3&name=Renamed"}, {"/tasks", "title=New&column=3"}, {"/tasks/1/move", "column=3"}, {"/columns/order", "previous=0,1,4,2&order=3,0,1,4,2"}} {
		if w := post(one+tc.tail, "alice", tc.body); w.Code < 400 {
			t.Fatalf("accepted hidden column at %s", tc.tail)
		}
	}
	check(post(one+"/tasks/2/restore", "alice", ""), 409)
	a.teams[key].Members["bob"] = member{Name: "Bob", Role: viewer}
	check(post(restore, "bob", ""), 403)
	v, e := os.ReadFile(child.path)
	if e != nil || !bytes.Equal(raw, v) {
		t.Fatal("archive altered tasks")
	}
	check(post(restore, "alice", ""), 303)
	reload()
	cb, _, _ := alice.boards[0].boardByPath("1")
	if columnCSV(cb.effectiveOrder()) != "0,1,3,4,2" || cb.columns[3] != "ReserveName" {
		t.Fatal("restore lost ID/name/order")
	}
	check(post(one+"/columns", "alice", "id=3&action=delete"), 303)
	assertHidden()
	check(post(one+"/columns/order", "alice", "previous=0,1,4,2&order=4,0,1,2"), 303)
	check(post(restore, "alice", ""), 303)
	reload()
	cb, _, _ = alice.boards[0].boardByPath("1")
	var others []int
	for _, id := range cb.effectiveOrder() {
		if id != 3 {
			others = append(others, id)
		}
	}
	if columnCSV(others) != "4,0,1,2" {
		t.Fatal("restoration overwrote newer order")
	}
	check(post(one+"/tasks/2/restore", "alice", ""), 303)
	marker := cb.path + ".archived-columns.json"
	if e = os.Mkdir(marker+".tmp", 0700); e != nil {
		t.Fatal(e)
	}
	check(post(one+"/columns/4/archive", "alice", "confirm=archive"), 500)
	if !strings.Contains(get(one, "alice").Body.String(), `id="column-4"`) {
		t.Fatal("failed save mutated cached board")
	}
	reload()
	if !strings.Contains(get(one, "alice").Body.String(), `id="column-4"`) {
		t.Fatal("failed save mutated persisted board")
	}
	check(post(p+"/archive", "alice", "selected_id="+key+"&confirm=archive"), 303)
	if get(list, "bob").Code < 400 || post(restore, "alice", "").Code < 400 {
		t.Fatal("archived project allowed column archive access")
	}
}
func TestCorruptColumnArchive(t *testing.T) {
	dir := t.TempDir() + "/"
	s, e := loadWorkspace(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(s.boards[0].path+".archived-columns.json", []byte("{invalid"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = loadWorkspace(dir, ""); e == nil {
		t.Fatal("corrupt archive was ignored")
	}
}

func TestOnlyRemainingColumnCannotArchive(t *testing.T) {
	dir := t.TempDir() + "/"
	s, e := loadWorkspace(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = save(s.boards[0].path+".columns.json", []string{"Only", "", ""}); e != nil {
		t.Fatal(e)
	}
	s, e = loadWorkspace(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	a := &auth{spaces: map[string]*Workspace{"local": s}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{project}/columns/{column}/archive", a.board)
	r := httptest.NewRequest("POST", "/projects/0/columns/0/archive", strings.NewReader("confirm=archive"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 409 {
		t.Fatalf("last column archive status %d", w.Code)
	}
	s, e = loadWorkspace(dir, "")
	if e != nil || columnCSV(s.boards[0].effectiveOrder()) != "0" {
		t.Fatal("last column changed")
	}
}
