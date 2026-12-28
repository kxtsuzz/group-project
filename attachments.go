package main

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

const maxUpload = 25 << 20

type Attachment struct {
	ID   string
	Name string
	Size int64
}

func (f Attachment) DisplaySize() string {
	if f.Size >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(f.Size)/(1<<20))
	}
	if f.Size >= 1024 {
		return fmt.Sprintf("%.1f KB", float64(f.Size)/1024)
	}
	return fmt.Sprintf("%d B", f.Size)
}

func parseUpload(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(256<<10))
	if err := r.ParseMultipartForm(maxUpload + (256 << 10)); err != nil {
		var limit *http.MaxBytesError
		if !errors.As(err, &limit) && !errors.Is(err, multipart.ErrMessageTooLarge) {
			uiError(w, r, "Ошибка формы", 400)
			return false
		}
		uiError(w, r, "Не удалось прочитать форму. Лимит загрузки — 25 МБ", 413)
		return false
	}
	var size int64
	for _, f := range r.MultipartForm.File["files"] {
		size += f.Size
	}
	if size > maxUpload {
		uiError(w, r, "Не удалось прочитать форму. Лимит загрузки — 25 МБ", 413)
		return false
	}
	return true
}

func (b *Board) attach(w http.ResponseWriter, r *http.Request, t *Task) bool {
	if r.MultipartForm == nil {
		return true
	}
	parts := r.MultipartForm.File["files"]
	names := make([]string, len(parts))
	for i, part := range parts {
		name := filepath.Base(strings.ReplaceAll(part.Filename, "\\", "/"))
		name = strings.Map(func(c rune) rune {
			if unicode.IsControl(c) {
				return -1
			}
			return c
		}, name)
		if strings.TrimSpace(name) == "" || name == "." || name == ".." {
			uiError(w, r, "Недопустимое имя файла", 400)
			return false
		}
		names[i] = name
	}
	for i, part := range parts {
		file := Attachment{ID: randomID(), Name: names[i], Size: part.Size}
		src, err := part.Open()
		if err == nil {
			err = b.storeAttachment(file, src)
			src.Close()
		}
		if err != nil {
			uiError(w, r, "Не удалось сохранить вложение", 500)
			return false
		}
		t.Files = append(t.Files, file)
	}
	return true
}

func (b *Board) storeAttachment(file Attachment, src io.Reader) error {
	dir := b.path + ".files"
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	dst, err := os.OpenFile(filepath.Join(dir, file.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// Check the requesting account and the task before opening a file.
// Return a copy of the metadata so downloads do not lock the board.
func (a *auth) lookupFile(r *http.Request) (string, Attachment, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.spaces["local"]
	if sid := readCookie(r, "session_id"); sid != "" {
		s = a.sessions[sid].space
	}
	if s == nil {
		return "", Attachment{}, false
	}
	target, i, _ := a.resolve(s, r.PathValue("project"))
	if target == nil {
		return "", Attachment{}, false
	}
	b, _, ok := target.boards[i].boardByPath(r.PathValue("board"))
	if !ok {
		return "", Attachment{}, false
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err == nil && id > 0 && id <= len(b.tasks) && b.tasks[id-1].ID == id && !b.tasks[id-1].Archived {
		for _, f := range b.tasks[id-1].Files {
			if f.ID == r.PathValue("file") && filepath.IsLocal(f.ID) {
				return filepath.Join(b.path+".files", f.ID), f, true
			}
		}
	}
	return "", Attachment{}, false
}

func (a *auth) download(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	s := a.spaces["local"]
	if sid := readCookie(r, "session_id"); sid != "" {
		s = a.sessions[sid].space
	}
	redirected := redirectProjectAlias(w, r, s)
	a.mu.Unlock()
	if redirected {
		return
	}
	path, f, ok := a.lookupFile(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	src, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer src.Close()
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	io.Copy(w, src)
}
