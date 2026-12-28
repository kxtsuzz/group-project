package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
)

// A missing marker is the legacy active state. Anything but true is corruption, not an unarchive.
func (b *Board) loadArchive() error {
	raw, err := readDocument(b.path + ".archived.json")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var archived bool
	if err = json.Unmarshal(raw, &archived); err != nil {
		return err
	}
	if !archived {
		return errors.New("invalid archive marker")
	}
	b.archived = true
	return nil
}
func (b *Board) archiveProject(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		uiError(w, r, "Ошибка формы", 405)
		return false
	}
	if !parseProjectForm(w, r) {
		return false
	}
	selected, confirm := r.PostForm["selected_id"], r.PostForm["confirm"]
	project := r.PathValue("project")
	if len(r.PostForm) != 2 || project == "" || len(selected) != 1 || selected[0] != project || len(confirm) != 1 || confirm[0] != "archive" {
		uiError(w, r, "Подтвердите выбранный проект", 400)
		return false
	}
	if !b.archived {
		if err := save(b.path+".archived.json", true); err != nil {
			uiError(w, r, "Не удалось архивировать проект", 500)
			return false
		}
		b.archived = true
	}
	return true
}
