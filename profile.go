package main

import (
	"bytes"
	"encoding/json"
	"html/template"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const maxPhoto = 5 << 20

type preferences struct {
	Language string
	Photo    []byte
}
type profileUI struct {
	Language, Account, Initial, ID string
	HasPhoto                       bool
}

func (profileUI) ServerLogin() bool { _, ok := os.LookupEnv("TASKCLOUD_WEB_REDIS_URL"); return ok }
func (s *Workspace) ui() profileUI {
	first, _ := utf8.DecodeRuneInString(s.account)
	return profileUI{s.prefs.Language, s.account, strings.ToUpper(string(first)), s.user(), len(s.prefs.Photo) > 0}
}
func (s *Workspace) readProfile() error {
	s.prefs.Language = "ru"
	raw, err := readDocument(s.dir + "profile.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &s.prefs)
}

func portrait(data []byte) ([]byte, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if int64(cfg.Width)*int64(cfg.Height) > 32000000 {
		return nil, io.ErrShortBuffer
	}
	src, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	side := min(cfg.Width, cfg.Height)
	size := min(side, 512)
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			out.Set(x, y, src.At((cfg.Width-side)/2+x*side/size, (cfg.Height-side)/2+y*side/size))
		}
	}
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 92})
	return buf.Bytes(), err
}

func (a *auth) profile(w http.ResponseWriter, r *http.Request) {
	sid := readCookie(r, "session_id")
	a.mu.Lock()
	s := a.sessions[sid].space
	if s == nil {
		a.mu.Unlock()
		http.Error(w, "login", 401)
		return
	}
	if r.Method == "GET" {
		photo := s.prefs.Photo
		a.mu.Unlock()
		if len(photo) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(photo)
		return
	}
	a.mu.Unlock()
	r.Body = http.MaxBytesReader(w, r.Body, maxPhoto+65536)
	if err := r.ParseMultipartForm(maxPhoto + 65536); err != nil {
		http.Error(w, "size", 413)
		return
	}
	lang := r.PostForm.Get("language")
	if lang != "ru" && lang != "en" {
		http.Error(w, "language", 400)
		return
	}
	var photo []byte
	if files := r.MultipartForm.File["avatar"]; len(files) > 0 {
		file := files[0]
		ext := strings.ToLower(filepath.Ext(file.Filename))
		if len(files) != 1 || (ext != ".jpg" && ext != ".jpeg") {
			http.Error(w, "format", 400)
			return
		}
		if file.Size > maxPhoto {
			http.Error(w, "size", 413)
			return
		}
		f, err := file.Open()
		if err != nil {
			http.Error(w, "format", 400)
			return
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "format", 400)
			return
		}
		photo, err = portrait(data)
		if err == io.ErrShortBuffer {
			http.Error(w, "pixels", 400)
			return
		}
		if err != nil {
			http.Error(w, "format", 400)
			return
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions[sid].space != s || r.PostForm.Get("account") != s.user() {
		http.Error(w, "login", 401)
		return
	}
	next := s.prefs
	next.Language = lang
	if photo != nil {
		next.Photo = photo
	}
	if save(s.dir+"profile.json", next) != nil {
		http.Error(w, "save", 500)
		return
	}
	s.prefs = next
	cookie(w, "language", lang, 31536000)
	w.WriteHeader(204)
}

func templates(file string, funcs template.FuncMap) *template.Template {
	return template.Must(template.New(file).Funcs(funcs).ParseFiles(file, "profile.html"))
}
