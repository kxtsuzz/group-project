package main

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestMultiBoardIsolation(t *testing.T) {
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
		for _, tail := range []string{"/tasks", "/columns", "/tasks/{id}/edit", "/tasks/{id}/move"} {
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
	two := p + "/boards/2"
	check(post(p+"/boards", "alice", "name=One"), 303)
	check(post(p+"/boards", "bob", "name=Two"), 303)
	check(get(two, "alice"), 200)
	for _, role := range []string{admin, editor, viewer} {
		a.teams[key].Members["bob"] = member{Name: "Bob", Role: role}
		check(get(one, "bob"), 200)
		if role != admin {
			check(post(p+"/boards", "bob", "name=Denied"), 403)
		}
	}
	check(get(one, "eve"), 403)
	check(get(p+"/boards/999", "alice"), 404)
	check(post(p+"/boards/999/tasks", "alice", "title=wrong&column=0"), 404)
	dup := post(p+"/boards", "alice", "name=One")
	if dup.Code != 409 {
		t.Fatalf("unexpected duplicate response %d", dup.Code)
	}
	check(get(p+"/boards/3", "alice"), 404)
	a.teams[key].Members["bob"] = member{Name: "Bob", Role: editor}
	upload := func(base, title, contents string) {
		t.Helper()
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		if e := m.WriteField("title", title); e != nil {
			t.Fatal(e)
		}
		if e := m.WriteField("column", "0"); e != nil {
			t.Fatal(e)
		}
		f, e := m.CreateFormFile("files", "note.txt")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.WriteString(f, contents); e != nil {
			t.Fatal(e)
		}
		if e = m.Close(); e != nil {
			t.Fatal(e)
		}
		w := call("POST", base+"/tasks", "bob", m.FormDataContentType(), &body)
		check(w, 303)
		if w.Header().Get("Location") != base+"#task-1" {
			t.Fatalf("unexpected first task redirect: %s", w.Header().Get("Location"))
		}
	}
	upload(p, "First legacy", "primary bytes")
	upload(one, "First extra", "extra bytes")
	check(post(one+"/columns", "alice", "name=ExclusiveColumn"), 303)
	check(post(one+"/tasks/1/edit", "bob", "column=0&title=EditedExtra"), 303)
	check(post(one+"/tasks/1/move", "bob", "column=1"), 303)
	alice = load("alice")
	a.spaces["alice"] = alice
	a.sessions["alice"] = session{space: alice}
	var paths []string
	for _, tc := range []struct {
		base, title, other, contents string
		extra                        bool
	}{{p, "First legacy", "EditedExtra", "primary bytes", false}, {one, "EditedExtra", "First legacy", "extra bytes", true}} {
		w := get(tc.base, "alice")
		check(w, 200)
		h := w.Body.String()
		if !strings.Contains(h, tc.title) || strings.Contains(h, tc.other) || strings.Contains(h, "ExclusiveColumn") != tc.extra {
			t.Fatal("board state crossed boundary or did not persist")
		}
		m := regexp.MustCompile(`href="([^"]*/tasks/1/files/[^"]+)"`).FindStringSubmatch(h)
		if len(m) != 2 {
			t.Fatal("missing file link")
		}
		paths = append(paths, m[1])
		w = get(m[1], "bob")
		check(w, 200)
		if w.Body.String() != tc.contents {
			t.Fatal("wrong board attachment")
		}
		if w := get(m[1], "eve"); w.Code != 403 && w.Code != 404 {
			t.Fatalf("outsider file status %d", w.Code)
		}
	}
	if w := get(one+strings.TrimPrefix(paths[0], p), "alice"); w.Code < 400 {
		t.Fatal("primary file accessible through extra board")
	}
	check(post(p+"/archive", "alice", "selected_id="+key+"&confirm=archive"), 303)
	for _, path := range append(paths, p, one, two) {
		if w := get(path, "bob"); w.Code < 400 {
			t.Fatal("archived resource served")
		}
	}
}
