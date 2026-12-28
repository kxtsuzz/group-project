package main

import (
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTaskMetadataServerOwned(t *testing.T) {
	b := Board{path: filepath.Join(t.TempDir(), "board.json"), columns: []string{"start", "other", "done"}}
	post := func(path, id string, ui profileUI) {
		f := url.Values{"column": {"1"}, "title": {"hello"}, "AuthorID": {"forged"}, "CreatedAt": {"2001-01-01"}}
		r := httptest.NewRequest("POST", path, strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		b.change(w, r, nil, ui)
		if w.Code != 303 {
			t.Fatal(w.Code)
		}
	}
	begin := time.Now().UTC()
	post("/tasks", "", profileUI{ID: "actual", Account: "Actor"})
	v := b.tasks[0]
	if v.AuthorID != "actual" || v.AuthorName != "Actor" || v.CreatedAt == nil || v.CreatedAt.Before(begin) || v.UpdatedAt == nil || !v.CreatedAt.Equal(*v.UpdatedAt) {
		t.Fatalf("creation metadata %+v", v.TaskMetadata)
	}
	for _, path := range []string{"/tasks/1/edit", "/tasks/1/move"} {
		before := time.Now().UTC()
		post(path, "1", profileUI{ID: "second", Account: "Other"})
		u := b.tasks[0]
		if u.AuthorID != v.AuthorID || u.AuthorName != v.AuthorName || !u.CreatedAt.Equal(*v.CreatedAt) || u.UpdatedAt.Before(before) {
			t.Fatal("invalid metadata on", path)
		}
	}
	b.tasks[0].TaskMetadata = TaskMetadata{}
	post("/tasks/1/edit", "1", profileUI{ID: "second"})
	legacy := b.tasks[0]
	if legacy.CreatedAt != nil || legacy.AuthorID != "" || legacy.UpdatedAt == nil {
		t.Fatal("legacy history fabricated or update missing")
	}
}
