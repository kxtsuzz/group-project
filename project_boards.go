package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

const primaryName = "Основная доска"

type boardChoice struct {
	ID        int
	Name, URL string
}

func (b *Board) boardByPath(raw string) (*Board, int, bool) {
	if b.archived {
		return nil, 0, false
	}
	if raw == "" || raw == "0" {
		return b, 0, true
	}
	i, e := strconv.Atoi(raw)
	if e != nil || i < 1 || i > len(b.children) || strconv.Itoa(i) != raw {
		return nil, 0, false
	}
	return b.children[i-1], i, true
}
func boardBaseFor(r *http.Request) string {
	base := "/projects/" + r.PathValue("project")
	if raw := r.PathValue("board"); raw != "" && raw != "0" {
		base += "/boards/" + raw
	}
	return base
}
func (b *Board) choices(r *http.Request, ui profileUI) []boardChoice {
	base := "/projects/" + r.PathValue("project")
	out := []boardChoice{{0, ui.T(primaryName), base}}
	for i, v := range b.children {
		out = append(out, boardChoice{i + 1, v.name, base + "/boards/" + strconv.Itoa(i+1)})
	}
	return out
}
func (b *Board) validName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 70
}
func (b *Board) hasName(name string) bool {
	if strings.EqualFold(name, primaryName) || strings.EqualFold(name, "Main board") {
		return true
	}
	for _, c := range b.children {
		if strings.EqualFold(name, c.name) {
			return true
		}
	}
	return false
}
func (b *Board) newChild(name string) *Board {
	return &Board{name: name, path: b.path + ".board-" + strconv.Itoa(len(b.children)+1) + ".json", columns: []string{"К выполнению", "В работе", "Готово"}}
}
func (b *Board) loadChildren() error {
	data, err := readDocument(b.path + ".boards.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var names []string
	if !utf8.Valid(data) || json.Unmarshal(data, &names) != nil || names == nil {
		return errors.New("invalid boards manifest")
	}
	for _, n := range names {
		if !b.validName(n) || b.hasName(n) {
			return errors.New("invalid board name in manifest")
		}
		child := b.newChild(n)
		if err := child.loadContent(); err != nil {
			return err
		}
		b.children = append(b.children, child)
	}
	return nil
}
func (b *Board) createChild(w http.ResponseWriter, r *http.Request) {
	if !parseProjectForm(w, r) {
		return
	}
	vals := r.PostForm["name"]
	if len(vals) != 1 {
		uiError(w, r, "Ошибка формы", 400)
		return
	}
	name := strings.TrimSpace(vals[0])
	if !b.validName(name) {
		uiError(w, r, "Введи название от 1 до 70 символов", 400)
		return
	}
	if b.hasName(name) {
		uiError(w, r, "Доска с таким названием уже есть", 409)
		return
	}
	names := make([]string, 0, len(b.children)+1)
	for _, child := range b.children {
		names = append(names, child.name)
	}
	if err := save(b.path+".boards.json", append(names, name)); err != nil {
		uiError(w, r, "Не удалось сохранить доску", 500)
		return
	}
	b.children = append(b.children, b.newChild(name))
	http.Redirect(w, r, boardBaseFor(r)+"/boards/"+strconv.Itoa(len(b.children)), 303)
}
func (b *Board) loadContent() error {
	if raw, err := readDocument(b.path + ".columns.json"); err == nil {
		if json.Unmarshal(raw, &b.columns) != nil || len(b.columns) <= doneID || strings.Join(b.columns, "") == "" {
			return errors.New("Проверьте колонки доски")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := b.loadColumnArchive(); err != nil {
		return err
	}
	if err := b.loadOrder(); err != nil {
		return err
	}
	data, err := readDocument(b.path)
	if err == nil {
		if err = json.Unmarshal(data, &b.tasks); err != nil {
			return err
		}
		for i, t := range b.tasks {
			if t.ID == 0 {
				continue
			}
			if t.ID != i+1 || t.Column < 0 || t.Column >= len(b.columns) || (!t.Archived && !b.columnActive(t.Column)) {
				return errors.New("Проверьте данные доски")
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}
