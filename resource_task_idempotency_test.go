package main

import (
	"context"
	"errors"
	"kanban/internal/resourceapi"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestResourceCreationIdempotency(t *testing.T) {
	t.Chdir(t.TempDir())
	uid := legacyWorkspaceID("github", "123")
	adir := "data/users/" + uid + "/"
	s, e := loadWorkspace(adir, "Fixture")
	if e != nil {
		t.Fatal(e)
	}
	project := s.key(0)
	ctx := context.Background()
	makeAuth := func(s *Workspace) *auth {
		return &auth{spaces: map[string]*Workspace{uid: s}, teams: map[string]team{}}
	}
	a := makeAuth(s)
	title := "Example"
	col := 0
	in := resourceapi.TaskInput{Title: &title, Column: &col, IdempotencyKey: "event-73"}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := a.resourceWrite(ctx, "github", "123", project, "0", "", "create", in)
			if err != nil || v.ID != 1 {
				t.Errorf("concurrent delivery: id=%v error=%v", v.ID, err)
			}
		}()
	}
	wg.Wait()
	if len(s.boards[0].tasks) != 1 {
		t.Fatal("duplicate in board")
	}
	changed := "Later title"
	if _, err := a.resourceWrite(ctx, "github", "123", project, "0", "1", "edit", resourceapi.TaskInput{Title: &changed}); err != nil {
		t.Fatal(err)
	}
	reloaded, e := loadWorkspace(adir, "Fixture")
	if e != nil {
		t.Fatal(e)
	}
	a = makeAuth(reloaded)
	v, e := a.resourceWrite(ctx, "github", "123", project, "0", "", "create", in)
	if e != nil || v.ID != 1 || len(reloaded.boards[0].tasks) != 1 {
		t.Fatal("retry after restart did not identify original")
	}
	other := in
	other.Title = &changed
	_, e = a.resourceWrite(ctx, "github", "123", project, "0", "", "create", other)
	var f resourceapi.Fault
	if !errors.As(e, &f) || f.Status != 409 {
		t.Fatal("expected conflicting body")
	}
	other = in
	other.IdempotencyKey = ""
	for j := 0; j < 2; j++ {
		if _, e = a.resourceWrite(ctx, "github", "123", project, "0", "", "create", other); e != nil {
			t.Fatal(e)
		}
	}
	if len(reloaded.boards[0].tasks) != 3 {
		t.Fatal("unkeyed creates must remain independent")
	}
}

func TestCreationReceiptAbsentFromEditableBoard(t *testing.T) {
	s, e := loadWorkspace(t.TempDir()+"/", "")
	if e != nil {
		t.Fatal(e)
	}
	title := "Receipt fixture"
	col := 0
	b := s.boards[0]
	_, e = writeTaskThroughBoard(context.Background(), b, profileUI{ID: "fixture"}, nil, "", "create", resourceapi.TaskInput{Title: &title, Column: &col, IdempotencyKey: "test-delivery-marker"})
	if e != nil {
		t.Fatal(e)
	}
	receipt := b.tasks[0].CreationReceipt
	if receipt == nil {
		t.Fatal("fixture missing persisted receipt")
	}
	req := httptest.NewRequest("GET", "/projects/0", nil)
	req.SetPathValue("project", "0")
	w := httptest.NewRecorder()
	s.handle(w, req, 0, profileUI{Language: "en"}, map[string]string{"0": "Fixture"}, permissions(owner), nil, nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, title) || !strings.Contains(body, "openTask(") {
		t.Fatal("missing editable board")
	}
	for _, x := range []string{receipt.RequestKey, receipt.Payload, "test-delivery-marker", "creation_receipt", "CreationReceipt"} {
		if strings.Contains(body, x) {
			t.Fatal("internal delivery metadata appeared in board output")
		}
	}
	if b.tasks[0].CreationReceipt != receipt {
		t.Fatal("rendering modified persisted model")
	}
}
