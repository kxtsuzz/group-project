package main

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
)

// Exercise the shared board handlers without contacting OAuth providers or the live server.
func TestStage8SharedTaskRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := func(id string) *Workspace {
		t.Helper()
		s, err := loadWorkspace("data/users/"+id+"/", id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	alice, bob := workspace("alice"), workspace("bob")
	key := alice.key(0)
	a := &auth{
		spaces:   map[string]*Workspace{"alice": alice, "bob": bob},
		sessions: map[string]session{"owner-session": {space: alice}, "editor-session": {space: bob}},
		teams:    map[string]team{key: {Members: map[string]member{"alice": {Name: "Alice", Role: owner}, "bob": {Name: "Bob", Role: editor}}}},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{project}/tasks", a.board)
	mux.HandleFunc("GET /projects/{project}/tasks/{id}/files/{file}", a.download)
	var input bytes.Buffer
	form := multipart.NewWriter(&input)
	for _, field := range [][2]string{{"title", "Shared card"}, {"column", "1"}, {"assignees", "alice"}, {"assignees", "bob"}} {
		if err := form.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	files := []struct{ name, content string }{{"notes.txt", "hello team"}, {"sample.bin", "\x00\xff\x01"}}
	for _, f := range files {
		part, err := form.CreateFormFile("files", f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(part, f.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/projects/"+key+"/tasks", &input)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: "session_id", Value: "editor-session"})
	posted := httptest.NewRecorder()
	mux.ServeHTTP(posted, req)
	if posted.Code != http.StatusSeeOther || posted.Header().Get("Location") != "/projects/"+key+"#task-1" {
		t.Fatalf("create: status=%d location=%q", posted.Code, posted.Header().Get("Location"))
	}
	// Replace the cached workspace so the following assertions exercise reloaded JSON and files.
	alice = workspace("alice")
	a.spaces["alice"] = alice
	a.sessions["owner-session"] = session{space: alice}
	tasks := alice.boards[0].tasks
	if len(tasks) != 1 {
		t.Fatalf("persisted task count=%d, want 1", len(tasks))
	}
	task := tasks[0]
	if task.ID != 1 || task.Column != 1 || task.Title != "Shared card" || !slices.Equal(task.Assignees, []string{"alice", "bob"}) || len(task.Files) != len(files) {
		t.Fatalf("unexpected persisted task: %+v", task)
	}
	for i, f := range files {
		attachment := task.Files[i]
		if attachment.Name != f.name || attachment.Size != int64(len(f.content)) {
			t.Fatalf("metadata: %+v", attachment)
		}
		download := httptest.NewRequest(http.MethodGet, "/projects/"+key+"/tasks/1/files/"+attachment.ID, nil)
		download.AddCookie(&http.Cookie{Name: "session_id", Value: "owner-session"})
		got := httptest.NewRecorder()
		mux.ServeHTTP(got, download)
		disposition, params, err := mime.ParseMediaType(got.Header().Get("Content-Disposition"))
		if got.Code != http.StatusOK || got.Body.String() != f.content || err != nil || disposition != "attachment" || params["filename"] != f.name {
			t.Fatalf("download %q: status=%d disposition=%s length=%d", f.name, got.Code, got.Header().Get("Content-Disposition"), got.Body.Len())
		}
	}
	// The same account now has the observer role: it can still read attachments but cannot edit.
	a.teams[key].Members["bob"] = member{Name: "Bob", Role: viewer}
	readOnlyDownload := httptest.NewRequest(http.MethodGet, "/projects/"+key+"/tasks/1/files/"+task.Files[0].ID, nil)
	readOnlyDownload.AddCookie(&http.Cookie{Name: "session_id", Value: "editor-session"})
	viewed := httptest.NewRecorder()
	mux.ServeHTTP(viewed, readOnlyDownload)
	if viewed.Code != http.StatusOK || viewed.Body.String() != files[0].content {
		t.Fatalf("observer download: status=%d length=%d", viewed.Code, viewed.Body.Len())
	}
	mux.HandleFunc("POST /projects/{project}/tasks/{id}/edit", a.board)
	edit := httptest.NewRequest(http.MethodPost, "/projects/"+key+"/tasks/1/edit", bytes.NewBufferString("title=Changed&column=0"))
	edit.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	edit.AddCookie(&http.Cookie{Name: "session_id", Value: "editor-session"})
	denied := httptest.NewRecorder()
	mux.ServeHTTP(denied, edit)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("observer edit: status=%d, want 403", denied.Code)
	}
	persisted := workspace("alice").boards[0].tasks
	if len(persisted) != 1 || !reflect.DeepEqual(persisted[0], task) {
		t.Fatalf("observer edit changed persisted card: %+v", persisted)
	}
}
