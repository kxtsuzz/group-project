package main

import (
	"bytes"
	"html/template"
	"os"
	"strings"
	"testing"
)

func TestRenameProjectDialogUI(t *testing.T) {
	src, e := os.ReadFile("board.html")
	if e != nil {
		t.Fatal(e)
	}
	const start = "{{if .Rights.Manage}}<dialog id=\"rename-project\""
	_, s, ok := strings.Cut(string(src), start)
	if !ok {
		t.Fatal("missing guarded dialog")
	}
	body, _, ok := strings.Cut(s, "</dialog>{{end}}")
	if !ok {
		t.Fatal("incomplete dialog")
	}
	tpl, e := template.New("dialog").Parse(start + body + "</dialog>{{end}}")
	if e != nil {
		t.Fatal(e)
	}
	for _, can := range []bool{false, true} {
		var b bytes.Buffer
		e = tpl.Execute(&b, struct {
			UI          profileUI
			Rights      struct{ Manage bool }
			ProjectName string
			Current     int
		}{profileUI{Language: "en"}, struct{ Manage bool }{can}, "A & B", 7})
		if e != nil {
			t.Fatal(e)
		}
		if !can && b.Len() != 0 {
			t.Fatal("dialog exposed to reader")
		}
		if can {
			for _, needle := range []string{"Rename project", "/projects/7/rename", "A &amp; B", "Cancel", "Save"} {
				if !strings.Contains(b.String(), needle) {
					t.Errorf("missing %q", needle)
				}
			}
		}
	}
}
