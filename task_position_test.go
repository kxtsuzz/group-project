package main

import (
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestColumnArrivalOrderAcrossReload(t *testing.T) {
	dir := t.TempDir() + string(os.PathSeparator)
	load := func() *Board {
		s, e := loadWorkspace(dir, "")
		if e != nil {
			t.Fatal(e)
		}
		return s.boards[0]
	}
	b := load()
	// Seed the JSON shape of legacy records: no Position and no migration on open.
	if err := save(b.path, []Task{{ID: 1, Title: "oldest", Column: 0}, {ID: 2, Title: "second", Column: 1}, {ID: 3, Title: "third", Column: 1}}); err != nil {
		t.Fatal(err)
	}
	b = load()
	post := func(id int, action string, col int) {
		raw := ""
		if id > 0 {
			raw = strconv.Itoa(id)
		}
		f := url.Values{"title": {"card"}, "column": {strconv.Itoa(col)}}
		r := httptest.NewRequest("POST", "/tasks/"+raw+"/"+action, strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("id", raw)
		w := httptest.NewRecorder()
		b.change(w, r, nil, profileUI{})
		if w.Code != 303 {
			t.Fatal(action, w.Code)
		}
	}
	check := func(want ...int) {
		t.Helper()
		b = load()
		var group []Task
		for _, v := range b.tasks {
			if v.Column == 1 && !v.Archived {
				group = append(group, v)
			}
		}
		sortColumnTasks(group)
		var got []int
		for _, v := range group {
			got = append(got, v.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("order %v want %v", got, want)
		}
	}
	check(2, 3)
	post(1, "move", 1)
	check(2, 3, 1)
	post(0, "", 1)
	check(2, 3, 1, 4)
	post(3, "edit", 1)
	check(2, 3, 1, 4)
	post(2, "edit", 0)
	post(2, "edit", 1)
	check(3, 1, 4, 2)
}

func TestTransferPreservesAttachmentAndOtherBoards(t *testing.T) {
	dir := t.TempDir() + string(os.PathSeparator)
	load := func() *Board {
		s, e := loadWorkspace(dir, "")
		if e != nil {
			t.Fatal(e)
		}
		return s.boards[0]
	}
	root := load()
	if err := save(root.path+".boards.json", []string{"neighbor"}); err != nil {
		t.Fatal(err)
	}
	root = load()
	neighbor := root.children[0]
	f := Attachment{ID: "fixture", Name: "notes.txt", Size: 7}
	if err := root.storeAttachment(f, strings.NewReader("payload")); err != nil {
		t.Fatal(err)
	}
	initial := []Task{{ID: 1, Column: 0, Title: "moved", Files: []Attachment{f}}, {ID: 2, Column: 1, Title: "peer"}, {ID: 3, Column: 2, Title: "third", Position: 9}, {ID: 4, Column: 2, Title: "fourth", Position: 3}}
	if err := save(root.path, initial); err != nil {
		t.Fatal(err)
	}
	if err := save(neighbor.path, []Task{{ID: 1, Column: 1, Title: "neighbor"}}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(neighbor.path)
	if err != nil {
		t.Fatal(err)
	}
	post := func(id int, action, form string) {
		root = load()
		r := httptest.NewRequest("POST", "/tasks/"+strconv.Itoa(id)+"/"+action, strings.NewReader(form))
		r.SetPathValue("id", strconv.Itoa(id))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		if action == "move" {
			root.change(w, r, nil, profileUI{})
		} else {
			root.transition(w, r, false)
		}
		if w.Code != 303 {
			t.Fatal(action, w.Code)
		}
	}
	post(1, "move", "column=1")
	post(2, "archive", "confirm=archive")
	post(2, "restore", "")
	root = load()
	arrived := root.tasks[0]
	if arrived.ID != 1 || arrived.Column != 1 || !slices.Equal(arrived.Files, []Attachment{f}) {
		t.Fatalf("lost moved task fields: %+v", arrived)
	}
	payload, err := os.ReadFile(root.path + ".files/" + f.ID)
	if err != nil || string(payload) != "payload" {
		t.Fatal("attachment contents changed", err)
	}
	if root.tasks[1].Archived || root.tasks[1].Position <= arrived.Position {
		t.Fatal("restored card did not go last")
	}
	if root.tasks[2].Position != 9 || root.tasks[3].Position != 3 {
		t.Fatal("untouched column reordered")
	}
	after, err := os.ReadFile(root.children[0].path)
	if err != nil || string(after) != string(before) {
		t.Fatal("neighbor board changed", err)
	}
}
