package main

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"
)

// The URL-encoded form may use twelve bytes for a single four-byte Unicode rune.
func parseProjectForm(w http.ResponseWriter, r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" {
		uiError(w, r, "Ошибка формы", 400)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err = r.ParseForm(); err != nil {
		status := 400
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			status = 413
		}
		uiError(w, r, "Ошибка формы", status)
		return false
	}
	return true
}

func checkDescription(w http.ResponseWriter, r *http.Request, required bool) (string, bool) {
	values := r.PostForm["description"]
	if len(values) == 0 && !required {
		return "", true
	}
	if len(values) != 1 || !utf8.ValidString(values[0]) {
		uiError(w, r, "Ошибка формы", 400)
		return "", false
	}
	d := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(values[0], "\r\n", "\n"), "\r", "\n"))
	if utf8.RuneCountInString(d) > 1000 {
		uiError(w, r, "Описание проекта должно содержать не более 1000 символов", 400)
		return "", false
	}
	return d, true
}
func (b *Board) loadDescription() error {
	raw, err := readDocument(b.path + ".description.json")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &b.description)
}
func (b *Board) saveDescription(w http.ResponseWriter, r *http.Request, d string) bool {
	// Write even an empty description: retrying a failed creation must not adopt an orphan sidecar.
	if err := save(b.path+".description.json", d); err != nil {
		uiError(w, r, "Не удалось сохранить описание проекта", 500)
		return false
	}
	b.description = d
	return true
}
func (b *Board) changeDescription(w http.ResponseWriter, r *http.Request) {
	if !parseProjectForm(w, r) {
		return
	}
	d, ok := checkDescription(w, r, true)
	if !ok || !b.saveDescription(w, r, d) {
		return
	}
	http.Redirect(w, r, "/projects/"+r.PathValue("project"), http.StatusSeeOther)
}
