package main

import (
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

var taskArchivePage = templates("task_archive.html", nil)

type archivedTaskRow struct {
	TaskMetadata
	archivedTime                  *time.Time
	ID                            int
	Title, ArchivedAt, ColumnName string
	NeedsColumn                   bool
}
type archiveColumn struct {
	ID   int
	Name string
}

func renderTaskArchive(w http.ResponseWriter, r *http.Request, ui profileUI, rights access, title, project string, cols []string, tasks []Task, order []int) {
	var rows []archivedTaskRow
	var choices []archiveColumn
	for _, i := range order {
		c := cols[i]
		if c != "" {
			choices = append(choices, archiveColumn{i, ui.Column(i, c)})
		}
	}
	for _, t := range tasks {
		if t.ID == 0 || !t.Archived {
			continue
		}
		row := archivedTaskRow{TaskMetadata: t.TaskMetadata, ID: t.ID, Title: t.Title, NeedsColumn: true}
		if t.ArchivedAt != nil {
			row.archivedTime = t.ArchivedAt
			row.ArchivedAt = t.ArchivedAt.UTC().Format(time.RFC3339)
		}
		if t.Column >= 0 && t.Column < len(cols) && cols[t.Column] != "" {
			row.ColumnName = ui.Column(t.Column, cols[t.Column])
			row.NeedsColumn = false
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch {
		case a.archivedTime == nil && b.archivedTime != nil:
			return false
		case a.archivedTime != nil && b.archivedTime == nil:
			return true
		case a.archivedTime != nil && !a.archivedTime.Equal(*b.archivedTime):
			return a.archivedTime.After(*b.archivedTime)
		default:
			return a.ID > b.ID
		}
	})
	w.Header().Set("Cache-Control", "no-store")
	if err := taskArchivePage.Execute(w, struct {
		UI                                 profileUI
		Rights                             access
		BoardBase, BoardTitle, ProjectName string
		Rows                               []archivedTaskRow
		Columns                            []archiveColumn
	}{ui, rights, boardBaseFor(r), title, project, rows, choices}); err != nil {
		log.Print(err)
	}
}
func (b *Board) transition(w http.ResponseWriter, r *http.Request, legacy bool) {
	raw := r.PathValue("id")
	id, err := strconv.Atoi(raw)
	restore := strings.HasSuffix(r.URL.Path, "/restore")
	if err != nil || id < 1 || strconv.Itoa(id) != raw || id > len(b.tasks) || b.tasks[id-1].ID != id || b.tasks[id-1].Archived != restore {
		uiError(w, r, "Задача не найдена", 404)
		return
	}
	if !legacy && !parseProjectForm(w, r) {
		return
	}
	next := append([]Task(nil), b.tasks...)
	t := &next[id-1]
	if restore {
		if len(r.PostForm) > 1 || (len(r.PostForm) == 1 && len(r.PostForm["column"]) != 1) {
			uiError(w, r, "Ошибка формы", 400)
			return
		}
		if !b.columnActive(t.Column) {
			raw := r.PostForm.Get("column")
			col, err := strconv.Atoi(raw)
			if err != nil || strconv.Itoa(col) != raw || !b.columnActive(col) {
				uiError(w, r, "Выбери колонку", 409)
				return
			}
			t.Column = col
		}
		if vals, ok := r.PostForm["column"]; ok && vals[0] != strconv.Itoa(t.Column) {
			uiError(w, r, "Ошибка формы", 400)
			return
		}
		t.Archived = false
		t.ArchivedAt = nil
		appendToColumn(next, id)
	} else {
		if !legacy && (len(r.PostForm) != 1 || len(r.PostForm["confirm"]) != 1 || r.PostForm.Get("confirm") != "archive") {
			uiError(w, r, "Ошибка формы", 400)
			return
		}
		now := time.Now().UTC()
		t.Archived = true
		t.ArchivedAt = &now
	}
	updated := time.Now().UTC()
	if t.ArchivedAt != nil {
		updated = *t.ArchivedAt
	}
	t.UpdatedAt = &updated
	if err := save(b.path, next); err != nil {
		uiError(w, r, "Не удалось сохранить доску", 500)
		return
	}
	b.tasks = next
	dest := boardBaseFor(r)
	if restore {
		dest += "#task-" + raw
	}
	http.Redirect(w, r, dest, 303)
}
