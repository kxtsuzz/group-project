package main

import (
	"context"
	"errors"
	"kanban/internal/resourceapi"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestResourceMutationMatchesWebBoard(t *testing.T) {
	makeBoard := func() *Board {
		t.Helper()
		s, e := loadWorkspace(t.TempDir()+"/", "")
		if e != nil {
			t.Fatal(e)
		}
		return s.boards[0]
	}
	a, b := makeBoard(), makeBoard()
	ctx := context.Background()
	actor := profileUI{ID: "fixture", Account: "Fixture"}
	people := map[string]string{"fixture": "Fixture"}
	web := func(path, id string, v url.Values) {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		b.change(w, r, people, actor)
		if w.Code != 303 {
			t.Fatalf("web status %d", w.Code)
		}
	}
	title, desc := "Card", "Details"
	col := 0
	ass := []string{"fixture"}
	lab := []string{"urgent"}
	input := resourceapi.TaskInput{Title: &title, Description: &desc, Column: &col, Labels: &lab, Assignees: &ass}
	if _, e := writeTaskThroughBoard(ctx, a, actor, people, "", "create", resourceapi.TaskInput{Title: &title}); e == nil {
		t.Fatal("missing column accepted")
	}
	n, e := writeTaskThroughBoard(ctx, a, actor, people, "", "create", input)
	if n != 1 || e != nil {
		t.Fatal(n, e)
	}
	vals := url.Values{"title": {title}, "description": {desc}, "column": {"0"}, "labels": lab, "assignees": ass}
	web("/tasks", "", vals)
	equal := func() {
		t.Helper()
		x, y := a.tasks[0], b.tasks[0]
		if x.CreatedAt == nil || x.UpdatedAt == nil || x.AuthorID != actor.ID {
			t.Fatal("missing server metadata")
		}
		x.CreatedAt = nil
		if len(x.AssignedAt) != len(y.AssignedAt) {
			t.Fatal("different assignments")
		}
		x.AssignedAt = nil
		y.AssignedAt = nil
		x.UpdatedAt = nil
		y.CreatedAt = nil
		y.UpdatedAt = nil
		if !reflect.DeepEqual(x, y) {
			t.Fatal("resource and web states differ")
		}
	}
	equal()
	files := []Attachment{{ID: "fixture", Name: "note.txt", Size: 2}}
	a.tasks[0].Files = files
	b.tasks[0].Files = files
	created := *a.tasks[0].CreatedAt
	edited := "Renamed"
	if _, err := writeTaskThroughBoard(ctx, a, actor, people, "1", "edit", resourceapi.TaskInput{Title: &edited, ExpectedUpdate: `"initial"`}); err != (resourceapi.Fault{Status: 412, Code: "task_changed"}) || a.tasks[0].Title != title {
		t.Fatal("stale edit accepted", err)
	}
	if _, e := writeTaskThroughBoard(ctx, a, actor, people, "1", "edit", resourceapi.TaskInput{Title: &edited}); e != nil {
		t.Fatal(e)
	}
	vals.Set("title", edited)
	web("/tasks/1/edit", "1", vals)
	equal()
	col = 1
	if _, e := writeTaskThroughBoard(ctx, a, actor, people, "1", "move", resourceapi.TaskInput{Column: &col}); e != nil {
		t.Fatal(e)
	}
	web("/tasks/1/move", "1", url.Values{"column": {"1"}})
	equal()
	if !a.tasks[0].CreatedAt.Equal(created) {
		t.Fatal("creation time changed")
	}
}

func TestResourceCannotMutateCardInArchivedColumn(t *testing.T) {
	s, e := loadWorkspace(t.TempDir()+"/", "")
	if e != nil {
		t.Fatal(e)
	}
	b := s.boards[0]
	b.archivedColumns = map[int]time.Time{1: time.Now().UTC()}
	b.tasks = []Task{{ID: 1, Column: 1, Title: "Hidden"}}
	title := "Renamed"
	target := 0
	for op, input := range map[string]resourceapi.TaskInput{"edit": {Title: &title}, "move": {Column: &target}} {
		_, err := writeTaskThroughBoard(context.Background(), b, profileUI{}, nil, "1", op, input)
		var f resourceapi.Fault
		if !errors.As(err, &f) || f.Status != 404 || f.Code != "not_found" {
			t.Fatalf("%s: want not_found, got %v", op, err)
		}
		if b.tasks[0].Column != 1 || b.tasks[0].Title != "Hidden" {
			t.Fatal("hidden card changed")
		}
	}
}
