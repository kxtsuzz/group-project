package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestProjectCatalogTemplate(t *testing.T) {
	tpl := templates("project_catalog.html", nil)
	for _, tc := range []struct{ lang, empty, shared, main string }{{"ru", "Нет доступных проектов", "Общий проект", "Основная доска"}, {"en", "No accessible projects", "Shared project", "Main board"}} {
		v := struct {
			UI       profileUI
			Projects []struct {
				Key, Name, Description, Role string
				Shared                       bool
				Boards                       []boardChoice
			}
		}{}
		v.UI.Language = tc.lang
		var b bytes.Buffer
		if e := tpl.Execute(&b, v); e != nil {
			t.Fatal(e)
		}
		if !strings.Contains(b.String(), tc.empty) || !strings.Contains(b.String(), `action="/projects"`) {
			t.Fatal("empty catalog must allow creation")
		}
		v.Projects = append(v.Projects, struct {
			Key, Name, Description, Role string
			Shared                       bool
			Boards                       []boardChoice
		}{"owner-0", "A & B", "Notes", "Наблюдатель", true, []boardChoice{{ID: 0, Name: "Основная доска", URL: "/projects/owner-0"}, {ID: 1, Name: "Tasks", URL: "/projects/owner-0/boards/1"}}})
		b.Reset()
		if e := tpl.Execute(&b, v); e != nil {
			t.Fatal(e)
		}
		for _, x := range []string{tc.shared, tc.main, "A &amp; B", "/projects/owner-0/boards/1", "Tasks"} {
			if !strings.Contains(b.String(), x) {
				t.Fatalf("missing %q", x)
			}
		}
	}
}
