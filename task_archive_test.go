package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestTaskArchiveRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	load := func(id string) *Workspace {
		t.Helper()
		w, e := loadWorkspace("data/users/"+id+"/", id)
		if e != nil {
			t.Fatal(e)
		}
		return w
	}
	alice, bob, eve := load("alice"), load("bob"), load("eve")
	k := alice.key(0)
	p := "/projects/" + k
	extra := p + "/boards/1"
	a := &auth{spaces: map[string]*Workspace{"alice": alice, "bob": bob, "eve": eve}, sessions: map[string]session{"alice": {space: alice}, "bob": {space: bob}, "eve": {space: eve}}, teams: map[string]team{k: {Name: "Fixture", Members: map[string]member{"alice": {Name: "Alice", Role: owner}, "bob": {Name: "Bob", Role: editor}}}}}
	mux := http.NewServeMux()
	for _, base := range []string{"/projects/{project}", "/projects/{project}/boards/{board}"} {
		for _, r := range []string{"GET " + base, "GET " + base + "/tasks/archived", "POST " + base + "/tasks", "POST " + base + "/columns", "POST " + base + "/tasks/{id}/move", "POST " + base + "/tasks/{id}/edit", "POST " + base + "/tasks/{id}/archive", "POST " + base + "/tasks/{id}/restore"} {
			mux.HandleFunc(r, a.board)
		}
		mux.HandleFunc("GET "+base+"/tasks/{id}/files/{file}", a.download)
	}
	mux.HandleFunc("POST /projects/{project}/boards", a.board)
	mux.HandleFunc("POST /projects/{project}/archive", a.board)
	req := func(method, path, user, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "session_id", Value: user})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	status := func(w *httptest.ResponseRecorder, n int) {
		t.Helper()
		if w.Code != n {
			t.Fatalf("status %d, want %d", w.Code, n)
		}
	}
	post := func(path, user, body string) *httptest.ResponseRecorder { return req("POST", path, user, body) }
	get := func(path, user string) *httptest.ResponseRecorder { return req("GET", path, user, "") }
	status(post(p+"/boards", "alice", "name=Second"), 303)
	target, _, ok := alice.boards[0].boardByPath("1")
	if !ok {
		t.Fatal("missing second board")
	}
	f := Attachment{ID: "file1", Name: "secret-fixture.txt", Size: 5}
	task := Task{ID: 1, Title: "Archive me", Description: "Unlisted marker", Due: "2033-05-13", Assignees: []string{"bob"}, Labels: []string{"urgent"}, Column: 3, Files: []Attachment{f}}
	if e := save(target.path, []Task{task, {ID: 0, Title: "Legacy tombstone"}}); e != nil {
		t.Fatal(e)
	}
	if e := save(target.path+".columns.json", []string{"A", "B", "Done", "Removable"}); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(target.path+".files", 0700); e != nil {
		t.Fatal(e)
	}
	filePath := target.path + ".files/" + f.ID
	if e := os.WriteFile(filePath, []byte("bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := save(alice.boards[0].path, []Task{{ID: 1, Title: "Primary fixture", Column: 0}}); e != nil {
		t.Fatal(e)
	}
	reload := func() { alice = load("alice"); a.spaces["alice"] = alice; a.sessions["alice"] = session{space: alice} }
	reload()
	edit := extra + "/tasks/1/edit"
	move := extra + "/tasks/1/move"
	archive := extra + "/tasks/1/archive"
	restore := extra + "/tasks/1/restore"
	list := extra + "/tasks/archived"
	file := extra + "/tasks/1/files/" + f.ID
	// A delete field sent to the wrong action must never erase the selected card.
	post(move, "alice", "column=3&action=delete")
	post(extra+"/tasks", "alice", "column=3&action=delete")
	if !strings.Contains(get(extra, "alice").Body.String(), task.Title) {
		t.Fatal("wrong route removed card")
	}
	if w := post(archive, "bob", ""); w.Code < 400 {
		t.Fatal("archive requires confirmation")
	}
	status(post(archive, "bob", "confirm=archive"), 303)
	reload()
	if w := get(extra, "alice"); w.Code != 200 || strings.Contains(w.Body.String(), task.Title) || strings.Contains(w.Body.String(), task.Description) || strings.Contains(w.Body.String(), task.Due) || strings.Contains(w.Body.String(), f.Name) || !regexp.MustCompile(` [—-] 0 · `).MatchString(w.Body.String()) {
		t.Fatal("archived card leaked into board or count")
	}
	for _, w := range []*httptest.ResponseRecorder{post(edit, "alice", "title=changed&column=1"), post(move, "alice", "column=1"), get(file, "alice")} {
		if w.Code < 400 {
			t.Fatal("archived task accepted ordinary access")
		}
	}
	for _, entry := range []struct{ base, contains string }{{p, "Primary fixture"}, {list, task.Title}} {
		w := get(entry.base, "bob")
		if w.Code != 200 || !strings.Contains(w.Body.String(), entry.contains) {
			t.Fatal("board isolation or archive visibility failed")
		}
	}
	if strings.Contains(get(p+"/tasks/archived", "alice").Body.String(), task.Title) {
		t.Fatal("archive listing crossed boards")
	}
	if w := get(list, "eve"); w.Code < 400 {
		t.Fatal("outsider read archive")
	}
	a.teams[k].Members["bob"] = member{Name: "Bob", Role: viewer}
	w := get(list, "bob")
	if w.Code != 200 || !strings.Contains(w.Body.String(), task.Title) || strings.Contains(w.Body.String(), restore) {
		t.Fatal("incorrect observer archive UI")
	}
	status(post(restore, "bob", ""), 403)
	status(post(archive, "bob", "confirm=archive"), 403)
	if b, e := os.ReadFile(filePath); e != nil || string(b) != "bytes" {
		t.Fatal("physical attachment changed")
	}
	for _, body := range []string{"column=1", "column=03"} {
		status(post(restore, "alice", body), 400)
	}
	if w := get(list, "alice"); strings.Contains(w.Body.String(), "Legacy tombstone") || !strings.Contains(w.Body.String(), task.Title) {
		t.Fatal("invalid restore changed archive or tombstone was listed")
	}
	status(post(extra+"/tasks/2/restore", "alice", "column=1"), 404)
	status(post(restore, "alice", ""), 303)
	reload()
	reb, _, _ := alice.boards[0].boardByPath("1")
	restored := reb.tasks[0]
	if restored.UpdatedAt == nil {
		t.Fatal("missing restoration timestamp")
	}
	if restored.Position < 1 {
		t.Fatal("missing restored position")
	}
	restored.Position = task.Position
	restored.UpdatedAt = task.UpdatedAt
	if !reflect.DeepEqual(restored, task) {
		t.Fatal("restoration changed persisted fields")
	}
	w = get(file, "alice")
	if w.Code != 200 || w.Body.String() != "bytes" {
		t.Fatal("restored attachment missing")
	}
	status(post(edit, "alice", "action=delete&column=3"), 303)
	if !strings.Contains(get(list, "alice").Body.String(), task.Title) {
		t.Fatal("legacy delete erased task")
	}
	status(post(extra+"/columns", "alice", "id=3&action=delete"), 303)
	status(post(restore, "alice", ""), 409)
	status(post(restore, "alice", "column=1"), 303)
	reload()
	reb, _, _ = alice.boards[0].boardByPath("1")
	task.Column = 1
	restored = reb.tasks[0]
	if restored.UpdatedAt == nil {
		t.Fatal("missing restoration timestamp")
	}
	if restored.Position < 1 {
		t.Fatal("missing restored position")
	}
	restored.Position = task.Position
	restored.UpdatedAt = task.UpdatedAt
	if !reflect.DeepEqual(restored, task) {
		t.Fatal("explicit restore did not preserve other fields")
	}
	task = reb.tasks[0]
	if e := os.Mkdir(reb.path+".tmp", 0700); e != nil {
		t.Fatal(e)
	}
	status(post(archive, "alice", "confirm=archive"), 500)
	if reb.tasks[0].Archived {
		t.Fatal("failed save mutated live archive status")
	}
	reload()
	diskBoard, _, _ := alice.boards[0].boardByPath("1")
	if diskBoard.tasks[0].Archived || !reflect.DeepEqual(diskBoard.tasks[0], task) {
		t.Fatal("failed save changed persisted card")
	}
	status(post(p+"/archive", "alice", "selected_id="+k+"&confirm=archive"), 303)
	for _, w := range []*httptest.ResponseRecorder{get(list, "alice"), get(file, "bob"), post(restore, "alice", "column=0")} {
		if w.Code < 400 {
			t.Fatal("archived project allowed card access")
		}
	}
}
