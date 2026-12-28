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
