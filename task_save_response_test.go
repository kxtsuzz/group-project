package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTaskEditorReceiptsAndRetry(t *testing.T) {
	local, err := loadWorkspace(t.TempDir()+string(os.PathSeparator), "")
	if err != nil {
		t.Fatal(err)
	}
	a := auth{spaces: map[string]*Workspace{"local": local}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /projects/{project}/tasks", a.board)
	mux.HandleFunc("POST /projects/{project}/tasks/{id}/edit", a.board)
	path := "/projects/0/tasks"
	submit := func(url, title string, names []string, accept string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		m := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"column": "0", "title": title, "description": "retained draft"} {
			if e := m.WriteField(k, v); e != nil {
				t.Fatal(e)
			}
		}
		for _, n := range names {
			p, e := m.CreateFormFile("files", n)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = p.Write([]byte("sample")); e != nil {
				t.Fatal(e)
			}
		}
		if e := m.Close(); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("POST", url, &buf)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, status int, key string) string {
		t.Helper()
		var msg map[string]string
		if w.Code != status || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &msg) != nil || len(msg) != 1 || msg[key] == "" {
			t.Fatalf("unexpected %d: %s", w.Code, w.Body.String())
		}
		return msg[key]
	}
	check(submit(path, "", []string{"a.txt"}, "application/json"), 400, "error")
	check(submit(path, "valid", []string{"ok.txt", ".."}, "application/json"), 400, "error")
	b := local.boards[0]
	if _, e := os.Stat(b.path + ".files"); !os.IsNotExist(e) || len(b.tasks) != 0 {
		t.Fatal("validation wrote a partial submission")
	}
	if loc := check(submit(path, "valid", []string{"a.txt"}, "application/json"), 201, "location"); loc != "/projects/0#task-1" {
		t.Fatal(loc)
	}
	check(submit(path+"/1/edit", "updated", nil, "application/json"), 200, "location")
	if len(b.tasks) != 1 || b.tasks[0].Title != "updated" || len(b.tasks[0].Files) != 1 {
		t.Fatal("retry or update yielded incorrect state")
	}
	if w := submit(path, "classic", nil, "text/html"); w.Code != 303 || w.Header().Get("Location") != "/projects/0#task-2" {
		t.Fatal("classic response changed")
	}
	r := httptest.NewRequest("POST", path, strings.NewReader("malformed"))
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "multipart/form-data; boundary=missing")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	check(w, 400, "error")
}
