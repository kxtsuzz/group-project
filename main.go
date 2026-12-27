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

const path = "data/board.json"

type Task struct {
	ID                 int
	Title, Description string
	Column             int
}

var columns = []string{"К выполнению", "В работе", "Готово"}
var page = template.Must(template.ParseFiles("board.html"))

type Board struct {
	mu    sync.Mutex
	tasks []Task
}

func (b *Board) show(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	tasks := append([]Task(nil), b.tasks...)
	b.mu.Unlock()
	groups := make([][]Task, len(columns))
	for _, task := range tasks {
		groups[task.Column] = append(groups[task.Column], task)
	}
	w.Header().Set("Cache-Control", "no-store")
	if err := page.Execute(w, struct {
		Columns []string
		Groups  [][]Task
		Total   int
	}{columns, groups, len(tasks)}); err != nil {
		log.Print(err)
	}
}

func save(tasks []Task) error {
	data, err := json.MarshalIndent(tasks, "", "  ")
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
	b.mu.Lock()
	defer b.mu.Unlock()
	next := append([]Task(nil), b.tasks...)
	if r.URL.Path == "/tasks" {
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
	if err := save(next); err != nil {
		log.Print(err)
		http.Error(w, "Не удалось сохранить доску", 500)
		return
	}
	b.tasks = next
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func main() {
	if err := os.MkdirAll("data", 0700); err != nil {
		log.Fatal(err)
	}
	b := new(Board)
	data, err := os.ReadFile(path)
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
	http.HandleFunc("GET /{$}", b.show)
	http.HandleFunc("GET /board.css", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "board.css") })
	http.HandleFunc("POST /tasks", b.change)
	http.HandleFunc("POST /tasks/{id}/move", b.change)
	log.Println("http://127.0.0.1:8787")
	log.Fatal(http.ListenAndServe("127.0.0.1:8787", http.DefaultServeMux))
}
