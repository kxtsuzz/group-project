package main

import (
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Task struct {
	ID                 int
	Title, Description string
	Column             int
	Due                string
	Labels             []string
}

var labels = map[string]string{
	"urgent": "Срочно", "bug": "Ошибка", "idea": "Идея",
	"design": "Дизайн", "code": "Разработка", "review": "Проверка",
}

// Существующие карточки используют ID 2 для завершённых задач.
const doneID = 2

func (s *Workspace) newBoard(name string, i int) *Board {
	return &Board{name: name, path: s.dir + boardPath(i), columns: []string{"К выполнению", "В работе", "Готово"}}
}

var page = template.Must(template.New("board.html").Funcs(template.FuncMap{
	"labels": func() map[string]string { return labels },
}).ParseFiles("board.html"))

type Board struct {
	columns []string
	name    string
	path    string
	tasks   []Task
}

type Workspace struct {
	dir     string
	account string
	mu      sync.Mutex
	boards  []*Board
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
	if err := save(s.dir+"projects.json", append(names, name)); err != nil {
		log.Print(err)
		http.Error(w, "Не удалось сохранить проект", 500)
		return
	}
	s.boards = append(s.boards, s.newBoard(name, len(names)))
	http.Redirect(w, r, "/projects/"+id, 303)
}

func boardPath(i int) string {
	if i == 0 {
		return "board.json"
	}
	return "board-" + strconv.Itoa(i) + ".json"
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
		if strings.HasSuffix(r.URL.Path, "/columns") {
			b.changeColumn(w, r)
			return
		}
		b.change(w, r)
		return
	}
	names := s.names()
	columns := b.columns
	tasks := append([]Task(nil), b.tasks...)
	s.mu.Unlock()
	order := make([]int, 0, len(columns))
	for id, name := range columns {
		if id != doneID && name != "" {
			order = append(order, id)
		}
	}
	if columns[doneID] != "" {
		order = append(order, doneID)
	}
	groups := make([][]Task, len(columns))
	total := 0
	for _, task := range tasks {
		if task.ID == 0 {
			continue
		}
		total++
		groups[task.Column] = append(groups[task.Column], task)
	}
	w.Header().Set("Cache-Control", "no-store")
	if err := page.Execute(w, struct {
		Columns []string
		Groups  [][]Task
		Total   int
		Names   []string
		Current int
		Order   []int
		Done    int
		Account string
	}{columns, groups, total, names, i, order, order[len(order)-1], s.account}); err != nil {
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

func (b *Board) changeColumn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	name := strings.TrimSpace(r.PostFormValue("name"))
	remove := r.PostForm.Get("action") == "delete"
	if !remove && (name == "" || utf8.RuneCountInString(name) > 50) {
		http.Error(w, "Введи название от 1 до 50 символов", 400)
		return
	}
	id := len(b.columns)
	if raw := r.PostForm.Get("id"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n >= len(b.columns) || b.columns[n] == "" {
			http.Error(w, "Колонка не найдена", 404)
			return
		}
		id = n
	}
	for i, n := range b.columns {
		if !remove && i != id && strings.EqualFold(name, n) {
			http.Error(w, "На доске уже есть колонка с таким названием", 409)
			return
		}
	}
	next := append([]string(nil), b.columns...)
	if remove {
		if id == len(next) {
			http.Error(w, "Укажи колонку", 400)
			return
		}
		for _, t := range b.tasks {
			if t.ID != 0 && t.Column == id {
				http.Error(w, "Сначала перенеси задачи в другую колонку", 409)
				return
			}
		}
		// Не переиспользуем номера колонок из старых вкладок.
		next[id] = ""
		if strings.Join(next, "") == "" {
			http.Error(w, "Оставь хотя бы одну колонку", 409)
			return
		}
	} else if id == len(next) {
		next = append(next, name)
	} else {
		next[id] = name
	}
	if err := save(b.path+".columns.json", next); err != nil {
		log.Print(err)
		http.Error(w, "Не удалось сохранить колонки", 500)
		return
	}
	b.columns = next
	if remove {
		http.Redirect(w, r, "/projects/"+r.PathValue("project"), 303)
		return
	}
	http.Redirect(w, r, "/projects/"+r.PathValue("project")+"#column-"+strconv.Itoa(id), 303)
}

func (b *Board) change(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ошибка формы", 400)
		return
	}
	col, err := strconv.Atoi(r.PostForm.Get("column"))
	if err != nil || col < 0 || col >= len(b.columns) || b.columns[col] == "" {
		http.Error(w, "Выбери колонку", 400)
		return
	}
	next := append([]Task(nil), b.tasks...)
	id := len(next) + 1
	if raw := r.PathValue("id"); raw != "" {
		id, err = strconv.Atoi(raw)
		if err != nil || id < 1 || id > len(next) || next[id-1].ID == 0 {
			http.Error(w, "Задача не найдена", 404)
			return
		}
	}
	remove := r.PostForm.Get("action") == "delete"
	if remove {
		if id > len(next) {
			http.Error(w, "Задача не найдена", 404)
			return
		}
		next[id-1] = Task{}
	} else if strings.HasSuffix(r.URL.Path, "/move") {
		next[id-1].Column = col
	} else {
		title := strings.TrimSpace(r.PostForm.Get("title"))
		desc := strings.TrimSpace(r.PostForm.Get("description"))
		if title == "" || utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(desc) > 1500 {
			http.Error(w, "Проверь название и описание", 400)
			return
		}
		due := r.PostForm.Get("due")
		if day, err := time.Parse(time.DateOnly, due); due != "" && (err != nil || day.Year() < 1) {
			http.Error(w, "Проверь дату выполнения", 400)
			return
		}
		task := Task{ID: id, Title: title, Description: desc, Column: col, Due: due}
		seen := make(map[string]bool)
		for _, key := range r.PostForm["labels"] {
			if _, ok := labels[key]; !ok || seen[key] {
				http.Error(w, "Проверь выбранные метки", 400)
				return
			}
			seen[key] = true
			task.Labels = append(task.Labels, key)
		}
		if id > len(next) {
			next = append(next, task)
		} else {
			next[id-1] = task
		}
	}
	if err := save(b.path, next); err != nil {
		log.Print(err)
		http.Error(w, "Не удалось сохранить доску", 500)
		return
	}
	b.tasks = next
	if remove {
		http.Redirect(w, r, "/projects/"+r.PathValue("project"), 303)
		return
	}
	http.Redirect(w, r, "/projects/"+r.PathValue("project")+"#task-"+strconv.Itoa(id), http.StatusSeeOther)
}

func loadWorkspace(dir, account string) (*Workspace, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &Workspace{dir: dir, account: account}
	names := []string{"Мой проект"}
	if raw, err := os.ReadFile(dir + "projects.json"); err == nil {
		if json.Unmarshal(raw, &names) != nil || len(names) == 0 {
			return nil, errors.New("Проверьте список проектов")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	for i, name := range names {
		b := s.newBoard(name, i)
		if raw, err := os.ReadFile(b.path + ".columns.json"); err == nil {
			if json.Unmarshal(raw, &b.columns) != nil || len(b.columns) <= doneID || strings.Join(b.columns, "") == "" {
				return nil, errors.New("Проверьте колонки доски")
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		data, err := os.ReadFile(b.path)
		if err == nil {
			if err = json.Unmarshal(data, &b.tasks); err != nil {
				return nil, err
			}
			for i, t := range b.tasks {
				if t.ID == 0 {
					continue
				}
				if t.ID != i+1 || t.Column < 0 || t.Column >= len(b.columns) || b.columns[t.Column] == "" {
					return nil, errors.New("Проверьте данные доски")
				}
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		s.boards = append(s.boards, b)
	}
	return s, nil
}

func main() {
	a := newAuth()
	http.Handle("GET /{$}", http.RedirectHandler("/projects/0", 302))
	http.HandleFunc("GET /projects/{project}", a.board)
	http.HandleFunc("POST /projects", a.board)
	http.HandleFunc("POST /projects/{project}/columns", a.board)
	http.HandleFunc("GET /board.css", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "board.css") })
	http.HandleFunc("POST /projects/{project}/tasks", a.board)
	http.HandleFunc("POST /projects/{project}/tasks/{id}/edit", a.board)
	http.HandleFunc("POST /projects/{project}/tasks/{id}/move", a.board)
	log.Println("http://127.0.0.1:8787")
	log.Fatal(http.ListenAndServe("127.0.0.1:8787", http.NewCrossOriginProtection().Handler(http.HandlerFunc(a.serve))))
}
