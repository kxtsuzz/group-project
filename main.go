package main

import (
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const registry = "data/projects.json"

type Task struct {
	ID                 int
	Title, Description string
	Column             int
}

var columns = []string{"К выполнению", "В работе", "Готово"}
var page = template.Must(template.ParseFiles("board.html"))

type Board struct {
	name  string
	path  string
	tasks []Task
}

type Workspace struct {
	mu     sync.Mutex
	boards []*Board
}

func (s *Workspace) names() []string {
	names := make([]string, len(s.boards))
	for i, b := range s.boards {
		names[i] = b.name
	}
	return names
}

func (s *Workspace) create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || utf8.RuneCountInString(name) > 70 {
		http.Error(w, "Введи название от 1 до 70 символов", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.names()
	for i, n := range names {
		if strings.EqualFold(name, n) {
			http.Redirect(w, r, "/projects/"+strconv.Itoa(i), 303)
			return
		}
	}
	id := strconv.Itoa(len(names))
	if err := save(registry, append(names, name)); err != nil {
		log.Print(err)
		http.Error(w, "Не удалось сохранить проект", 500)
		return
	}
	s.boards = append(s.boards, &Board{name: name, path: boardPath(len(names))})
	http.Redirect(w, r, "/projects/"+id, 303)
}

func boardPath(i int) string {
	if i == 0 {
		return "data/board.json"
	}
	return "data/board-" + strconv.Itoa(i) + ".json"
}

func (s *Workspace) handle(w http.ResponseWriter, r *http.Request) {
	i, err := strconv.Atoi(r.PathValue("project"))
	s.mu.Lock()
	if err != nil || i < 0 || i >= len(s.boards) {
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	b := s.boards[i]
	if r.Method == "POST" {
		defer s.mu.Unlock()
		b.change(w, r)
		return
	}
	names := s.names()
	tasks := append([]Task(nil), b.tasks...)
	s.mu.Unlock()
	groups := make([][]Task, len(columns))
	for _, task := range tasks {
		groups[task.Column] = append(groups[task.Column], task)
	}
	w.Header().Set("Cache-Control", "no-store")
	if err := page.Execute(w, struct {
		Columns []string
		Groups  [][]Task
		Total   int
		Names   []string
		Current int
	}{columns, groups, len(tasks), names, i}); err != nil {
		log.Print(err)
	}
}

func save(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func (b *Board) change(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ошибка формы", 400)
		return
	}
	col, err := strconv.Atoi(r.PostForm.Get("column"))
	if err != nil || col < 0 || col >= len(columns) {
		http.Error(w, "Выбери колонку", 400)
		return
	}
	next := append([]Task(nil), b.tasks...)
	if r.PathValue("id") == "" {
		title := strings.TrimSpace(r.PostForm.Get("title"))
		desc := strings.TrimSpace(r.PostForm.Get("description"))
		if title == "" || utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(desc) > 1500 {
			http.Error(w, "Проверь название и описание", 400)
			return
		}
		next = append(next, Task{len(next) + 1, title, desc, col})
	} else {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id < 1 || id > len(next) {
			http.Error(w, "Задача не найдена", 404)
			return
		}
		next[id-1].Column = col
	}
	if err := save(b.path, next); err != nil {
		log.Print(err)
		http.Error(w, "Не удалось сохранить доску", 500)
		return
	}
	b.tasks = next
	http.Redirect(w, r, "/projects/"+r.PathValue("project"), http.StatusSeeOther)
}

func main() {
	if err := os.MkdirAll("data", 0700); err != nil {
		log.Fatal(err)
	}
	s := new(Workspace)
	names := []string{"Мой проект"}
	if raw, err := os.ReadFile(registry); err == nil {
		if json.Unmarshal(raw, &names) != nil || len(names) == 0 {
			log.Fatal("Проверьте список проектов")
		}
	} else if !os.IsNotExist(err) {
		log.Fatal(err)
	}
	for i, name := range names {
		b := &Board{name: name, path: boardPath(i)}
		data, err := os.ReadFile(b.path)
		if err == nil {
			if err = json.Unmarshal(data, &b.tasks); err != nil {
				log.Fatal(err)
			}
			for i, t := range b.tasks {
				if t.ID != i+1 || t.Column < 0 || t.Column >= len(columns) {
					log.Fatal("Проверьте данные доски")
				}
			}
		} else if !os.IsNotExist(err) {
			log.Fatal(err)
		}
		s.boards = append(s.boards, b)
	}
	http.Handle("GET /{$}", http.RedirectHandler("/projects/0", 302))
	http.HandleFunc("GET /projects/{project}", s.handle)
	http.HandleFunc("POST /projects", s.create)
	http.HandleFunc("GET /board.css", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "board.css") })
	http.HandleFunc("POST /projects/{project}/tasks", s.handle)
	http.HandleFunc("POST /projects/{project}/tasks/{id}/move", s.handle)
	log.Println("http://127.0.0.1:8787")
	log.Fatal(http.ListenAndServe("127.0.0.1:8787", http.DefaultServeMux))
}
