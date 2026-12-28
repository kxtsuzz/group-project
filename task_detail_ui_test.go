package main

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
)

func TestTaskDetailReadOnlyUI(t *testing.T) {
	tpl := templates("task_detail.html", template.FuncMap{"labels": func() map[string]string { return labels }})
	for _, tc := range []struct{ lang, empty string }{{"ru", "Не указано"}, {"en", "Not specified"}} {
		v := struct {
			UI                                             profileUI
			BoardBase, BoardTitle, ProjectName, ColumnName string
			Position                                       int
			Task                                           Task
			People                                         map[string]string
		}{UI: profileUI{Language: tc.lang}, BoardBase: "/projects/0/boards/2", Task: Task{ID: 3, Title: "Sample & title"}, Position: 1}
		var b bytes.Buffer
		if err := tpl.Execute(&b, v); err != nil {
			t.Fatal(err)
		}
		s := b.String()
		if strings.Count(s, tc.empty) < 8 || !strings.Contains(s, "Sample &amp; title") || !strings.Contains(s, "/projects/0/boards/2#task-3") {
			t.Fatal("empty fields, title or board back-link missing")
		}
		v.Task.Files = []Attachment{{ID: "fixture", Name: "note.txt", Size: 1}}
		v.Task.Assignees = []string{"demo"}
		v.People = map[string]string{"demo": "Example Person"}
		b.Reset()
		if e := tpl.Execute(&b, v); e != nil {
			t.Fatal(e)
		}
		s = b.String()
		if !strings.Contains(s, "Example Person") || !strings.Contains(s, "/projects/0/boards/2/tasks/3/files/fixture") {
			t.Fatal("assignee or scoped attachment missing")
		}
	}
}
