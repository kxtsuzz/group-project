package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestColumnOrderLifecycle(t *testing.T) {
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
		for _, tail := range []string{"/tasks", "/columns", "/columns/order", "/tasks/{id}/edit", "/tasks/{id}/move"} {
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
	f := Attachment{ID: "fixture", Name: "note.txt", Size: 4}
	tasks := []Task{{ID: 1, Title: "open", Column: 0}, {ID: 2, Title: "finished", Column: 2, Files: []Attachment{f}}, {ID: 3, Title: "archived", Column: 1, Archived: true}}
	if e := save(child.path, tasks); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(child.path+".files", 0700); e != nil {
		t.Fatal(e)
	}
	file := child.path + ".files/" + f.ID
	if e := os.WriteFile(file, []byte("note"), 0600); e != nil {
		t.Fatal(e)
	}
	taskBytes, e := os.ReadFile(child.path)
	if e != nil {
		t.Fatal(e)
	}
	reload := func() { alice = load("alice"); a.spaces["alice"] = alice; a.sessions["alice"] = session{space: alice} }
	reload()
	pattern := regexp.MustCompile(`<article id="column-([0-9]+)">`)
	order := func(base, want string) {
		t.Helper()
		w := get(base, "alice")
		check(w, 200)
		var ids []string
		for _, m := range pattern.FindAllStringSubmatch(w.Body.String(), -1) {
			ids = append(ids, m[1])
		}
		if strings.Join(ids, ",") != want {
			t.Fatalf("column order=%v want %s", ids, want)
		}
		if base == one && !regexp.MustCompile(` [—-] 2 · [^<]+ [—-] 1</p>`).MatchString(w.Body.String()) {
			t.Fatal("completed or visible task count changed")
		}
	}
	order(one, "0,1,2")
	route := one + "/columns/order"
	form := "previous=0,1,2&order=1,0,2"
	for _, role := range []string{editor, viewer} {
		a.teams[key].Members["bob"] = member{Name: "Bob", Role: role}
		check(post(route, "bob", form), 403)
	}
	check(post(route, "eve", form), 403)
	order(one, "0,1,2")
	a.teams[key].Members["bob"] = member{Name: "Bob", Role: admin}
	check(post(route, "bob", form), 303)
	reload()
	order(one, "1,0,2")
	order(p, "0,1,2")
	manifest := child.path + ".column-order.json"
	prior, e := os.ReadFile(manifest)
	if e != nil {
		t.Fatal(e)
	}
	for _, body := range []string{form, "previous=1,0,2&order=01,0,2", "previous=1,0,2&order=1,1,2", "previous=1,0,2&order=0,2", "previous=1,0,2&order=1,0,2,3", "previous=1,0,2&order=2,0,1", "order=0,1,2", "previous=1,0,2&order=0,1,2&order=1,0,2"} {
		w := post(route, "alice", body)
		if w.Code != 400 && w.Code != 409 {
			t.Fatalf("invalid form returned %d", w.Code)
		}
		v, e := os.ReadFile(manifest)
		if e != nil || !bytes.Equal(v, prior) {
			t.Fatal("invalid form changed saved preference")
		}
	}
	check(post(one+"/columns", "alice", "name=New"), 303)
	reload()
	order(one, "1,0,3,2")
	check(post(route, "alice", "previous=1,0,2&order=0,1,2"), 409)
	check(post(route, "alice", "previous=1,0,3,2&order=3,0,1,2"), 303)
	check(post(one+"/columns", "alice", "id=3&action=delete"), 303)
	reload()
	order(one, "0,1,2")
	check(post(route, "alice", "previous=3,0,1,2&order=0,3,1,2"), 409)
	if w := post(route, "alice", "previous=0,1,2&order=0,3,2"); w.Code != 400 && w.Code != 409 {
		t.Fatal("removed ID accepted")
	}
	if e := os.Mkdir(manifest+".tmp", 0700); e != nil {
		t.Fatal(e)
	}
	saved, e := os.ReadFile(manifest)
	if e != nil {
		t.Fatal(e)
	}
	check(post(route, "alice", form), 500)
	order(one, "0,1,2")
	got, e := os.ReadFile(manifest)
	if e != nil || !bytes.Equal(saved, got) {
		t.Fatal("save failure changed manifest")
	}
	reload()
	order(one, "0,1,2")
	for path, want := range map[string][]byte{file: []byte("note"), child.path: taskBytes} {
		got, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(got, want) {
			t.Fatal("reorder changed task or attachment bytes")
		}
	}
	check(post(p+"/archive", "alice", "selected_id="+key+"&confirm=archive"), 303)
	if w := post(route, "alice", form); w.Code < 400 {
		t.Fatal("archived project accepted reordering")
	}
}
func TestInvalidColumnOrderManifest(t *testing.T) {
	dir := t.TempDir() + "/"
	s, e := loadWorkspace(dir, "")
	if e != nil {
		t.Fatal(e)
	}
	path := s.boards[0].path + ".column-order.json"
	if e = os.WriteFile(path, []byte("{not JSON"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = loadWorkspace(dir, ""); e == nil {
		t.Fatal("corrupt preference ignored")
	}
}
