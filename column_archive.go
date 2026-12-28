package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (b *Board) columnActive(id int) bool {
	if id < 0 || id >= len(b.columns) || b.columns[id] == "" {
		return false
	}
	_, archived := b.archivedColumns[id]
	return !archived
}
func (b *Board) activeColumns() []string {
	cols := append([]string(nil), b.columns...)
	for id := range b.archivedColumns {
		cols[id] = ""
	}
	return cols
}
func (b *Board) loadColumnArchive() error {
	raw, err := readDocument(b.path + ".archived-columns.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	bad := errors.New("invalid column archive")
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return bad
	}
	markers := map[int]time.Time{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return bad
		}
		k, ok := key.(string)
		id, err := strconv.Atoi(k)
		if !ok || err != nil || strconv.Itoa(id) != k || id < 0 || id >= len(b.columns) || b.columns[id] == "" {
			return bad
		}
		if _, ok := markers[id]; ok {
			return bad
		}
		var at time.Time
		if d.Decode(&at) != nil || at.IsZero() {
			return bad
		}
		markers[id] = at.UTC()
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return bad
	}
	for id, name := range b.columns {
		if _, hidden := markers[id]; name != "" && !hidden {
			b.archivedColumns = markers
			return nil
		}
	}
	return bad
}

type columnArchiveRow struct {
	ID               int
	Name, ArchivedAt string
	at               time.Time
}

func (b *Board) columnArchiveRows(ui profileUI) []columnArchiveRow {
	var rows []columnArchiveRow
	for id, at := range b.archivedColumns {
		rows = append(rows, columnArchiveRow{id, ui.Column(id, b.columns[id]), at.UTC().Format(time.RFC3339), at})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].at.Equal(rows[j].at) {
			return rows[i].ID > rows[j].ID
		}
		return rows[i].at.After(rows[j].at)
	})
	return rows
}

var columnArchivePage = templates("column_archive.html", nil)

func renderColumnArchive(w http.ResponseWriter, r *http.Request, ui profileUI, rights access, title, project string, rows []columnArchiveRow) {
	w.Header().Set("Cache-Control", "no-store")
	if err := columnArchivePage.Execute(w, struct {
		UI                                 profileUI
		Rights                             access
		BoardBase, BoardTitle, ProjectName string
		Rows                               []columnArchiveRow
	}{ui, rights, boardBaseFor(r), title, project, rows}); err != nil {
		log.Print(err)
	}
}
func (b *Board) columnTransition(w http.ResponseWriter, r *http.Request, raw string, legacy bool) {
	restore := !legacy && strings.HasSuffix(r.URL.Path, "/restore")
	id, err := strconv.Atoi(raw)
	if err != nil || strconv.Itoa(id) != raw || id < 0 || id >= len(b.columns) || b.columns[id] == "" || b.columnActive(id) == restore {
		uiError(w, r, "Колонка не найдена", 404)
		return
	}
	if !legacy {
		if !parseProjectForm(w, r) {
			return
		}
		if (restore && len(r.PostForm) != 0) || (!restore && (len(r.PostForm) != 1 || len(r.PostForm["confirm"]) != 1 || r.PostForm.Get("confirm") != "archive")) {
			uiError(w, r, "Ошибка формы", 400)
			return
		}
	}
	next := map[int]time.Time{}
	for k, v := range b.archivedColumns {
		if k != id {
			next[k] = v
		}
	}
	if !restore {
		order := b.effectiveOrder()
		if len(order) <= 1 {
			uiError(w, r, "Оставь хотя бы одну колонку", 409)
			return
		}
		if order[len(order)-1] == id {
			uiError(w, r, "Завершающую колонку нельзя архивировать", 409)
			return
		}
		for _, t := range b.tasks {
			if t.ID != 0 && !t.Archived && t.Column == id {
				uiError(w, r, "Сначала перенеси задачи в другую колонку", 409)
				return
			}
		}
		next[id] = time.Now().UTC()
	}
	if err = save(b.path+".archived-columns.json", next); err != nil {
		uiError(w, r, "Не удалось сохранить архив колонок", 500)
		return
	}
	b.archivedColumns = next
	http.Redirect(w, r, boardBaseFor(r), 303)
}
