package main

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

// Caller holds the owning workspace lock. Only the owner's project registry is authoritative.
func (s *Workspace) renameProject(w http.ResponseWriter, r *http.Request, i int) {
	if !parseProjectForm(w, r) {
		return
	}
	values := r.PostForm["name"]
	if len(r.PostForm) != 1 || len(values) != 1 {
		uiError(w, r, "Ошибка формы", 400)
		return
	}
	name := strings.TrimSpace(values[0])
	if !utf8.ValidString(name) || name == "" || utf8.RuneCountInString(name) > 70 {
		uiError(w, r, "Введи название от 1 до 70 символов", 400)
		return
	}
	for id, b := range s.boards {
		if id != i && !b.archived && strings.EqualFold(b.name, name) {
			uiError(w, r, "Проект с таким названием уже есть", 409)
			return
		}
	}
	if s.boards[i].name != name {
		names := s.names()
		names[i] = name
		if err := save(s.dir+"projects.json", names); err != nil {
			uiError(w, r, "Не удалось сохранить проект", 500)
			return
		}
		s.boards[i].name = name
	}
	http.Redirect(w, r, "/projects/"+r.PathValue("project"), 303)
}
