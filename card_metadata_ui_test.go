package main

import (
	"bytes"
	"html/template"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCardMetadataMarkup(t *testing.T) {
	for _, file := range []string{"board.html", "task_archive.html"} {
		t.Run(file, func(t *testing.T) {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			_, after, ok := strings.Cut(string(src), `<dl class="card-meta">`)
			if !ok {
				t.Fatal("missing metadata block")
			}
			fragment, _, ok := strings.Cut(after, "</dl>")
			if !ok {
				t.Fatal("missing metadata end")
			}
			tpl, err := template.New("card").Parse("{{range .Rows}}" + fragment + "{{end}}")
			if err != nil {
				t.Fatal(err)
			}
			stamp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			type row struct {
				AuthorName           string
				CreatedAt, UpdatedAt *time.Time
			}
			for _, v := range []struct{ lang, author, created, updated string }{{"ru", "Автор", "Создана", "Обновлена"}, {"en", "Author", "Created", "Updated"}} {
				var b bytes.Buffer
				err = tpl.Execute(&b, struct {
					UI   profileUI
					Rows []row
				}{profileUI{Language: v.lang}, []row{{"A & B", &stamp, &stamp}, {}}})
				if err != nil {
					t.Fatal(err)
				}
				h := b.String()
				for _, expected := range []string{v.author, v.created, v.updated, "A &amp; B", `datetime="2026-01-02T03:04:05Z"`} {
					if !strings.Contains(h, expected) {
						t.Errorf("missing %s", expected)
					}
				}
				if strings.Count(h, "—") != 3 {
					t.Error("legacy card must show three unknown values")
				}
			}
		})
	}
}
