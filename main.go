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
	CreationReceipt *creationReceipt `json:"creation_receipt,omitempty"`
	Position        int              `json:"Position,omitempty"`
	TaskMetadata
	Archived           bool       `json:"Archived,omitempty"`
	ArchivedAt         *time.Time `json:"ArchivedAt,omitempty"`
	Files              []Attachment
	ID                 int
	Title, Description string
	Column             int
	Due                string
	Labels             []string
	Assignees          []string
	AssignedAt         map[string]int64 `json:"assigned_at,omitempty"`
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

var page = templates("board.html", template.FuncMap{
	"labels": func() map[string]string { return labels },
})

type Board struct {
	archivedColumns map[int]time.Time
	orderPreference []int
	children        []*Board
	archived        bool
	description     string
	columns         []string
	name            string
	path            string
	tasks           []Task
}

type Workspace struct {
	prefs   preferences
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
	if !parseProjectForm(w, r) {
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if !utf8.ValidString(name) || name == "" || utf8.RuneCountInString(name) > 70 {
		uiError(w, r, "Введи название от 1 до 70 символов", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.names()
	for i, n := range names {
		if !s.boards[i].archived && strings.EqualFold(name, n) {
			http.Redirect(w, r, "/projects/"+strconv.Itoa(i), 303)
			return
		}
	}
	d, ok := checkDescription(w, r, false)
	if !ok {
		return
	}
	board := s.newBoard(name, len(names))
	if !board.saveDescription(w, r, d) {
		return
	}
	id := strconv.Itoa(len(names))
	if err := save(s.dir+"projects.json", append(names, name)); err != nil {
		log.Print(err)
		uiError(w, r, "Не удалось сохранить проект", 500)
		return
	}
	s.boards = append(s.boards, board)
	http.Redirect(w, r, "/projects/"+id, 303)
}

func boardPath(i int) string {
	if i == 0 {
		return "board.json"
	}
	return "board-" + strconv.Itoa(i) + ".json"
}

func (s *Workspace) handle(w http.ResponseWriter, r *http.Request, i int, ui profileUI, names map[string]string, rights access, people map[string]string, choices []archiveChoice) {
	s.mu.Lock()
	primary := s.boards[i]
	b, boardID, ok := primary.boardByPath(r.PathValue("board"))
	if !ok {
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if r.Method == "POST" {
		defer s.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/boards") {
			if !rights.Manage {
				uiError(w, r, "Недостаточно прав для изменения проекта", 403)
				return
			}
			primary.createChild(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/rename") {
			if !rights.Manage {
				uiError(w, r, "Недостаточно прав для изменения проекта", 403)
				return
			}
			s.renameProject(w, r, i)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/description") {
			if !rights.Manage {
				uiError(w, r, "Недостаточно прав для изменения проекта", http.StatusForbidden)
				return
			}
			b.changeDescription(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/columns/order") {
			if !rights.Manage {
				uiError(w, r, "Недостаточно прав для изменения проекта", 403)
				return
			}
			b.changeOrder(w, r)
			return
		}
		if raw := r.PathValue("column"); raw != "" {
			if !rights.Manage {
				uiError(w, r, "Недостаточно прав для изменения проекта", 403)
				return
			}
			b.columnTransition(w, r, raw, false)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/columns") {
			if !rights.Manage {
				uiError(w, r, "Недостаточно прав для изменения проекта", 403)
				return
			}
			b.changeColumn(w, r)
			return
		}
		if !rights.Edit {
			uiError(w, r, "Недостаточно прав для изменения проекта", 403)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/archive") || strings.HasSuffix(r.URL.Path, "/restore") {
			b.transition(w, r, false)
			return
		}
		b.change(w, r, people, ui)
		return
	}
	description := primary.description
	boardChoices := primary.choices(r, ui)
	boardTitle := boardChoices[boardID].Name
	columns := b.activeColumns()
	columnArchiveCount := len(b.archivedColumns)
	if strings.HasSuffix(r.URL.Path, "/columns/archived") {
		rows := b.columnArchiveRows(ui)
		s.mu.Unlock()
		renderColumnArchive(w, r, ui, rights, boardTitle, primary.name, rows)
		return
	}
	if raw := r.PathValue("id"); raw != "" {
		detail, ok := b.detailFor(raw, ui, rights, boardBaseFor(r), boardTitle, primary.name, people)
		s.mu.Unlock()
		if !ok {
			uiError(w, r, "Задача не найдена", 404)
			return
		}
		renderTaskDetail(w, detail)
		return
	}
	order := b.effectiveOrder()
	tasks := append([]Task(nil), b.tasks...)
	s.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/tasks/archived") {
		renderTaskArchive(w, r, ui, rights, boardTitle, primary.name, columns, tasks, order)
		return
	}
	archiveCount := 0
	groups := make([][]Task, len(columns))
	total := 0
	for _, task := range tasks {
		if task.ID == 0 {
			continue
		}
		if task.Archived {
			archiveCount++
			continue
		}
		total++
		task.CreationReceipt = nil // Internal delivery metadata is not part of the board UI.
		groups[task.Column] = append(groups[task.Column], task)
	}
	for _, group := range groups {
		sortColumnTasks(group)
	}
	w.Header().Set("Cache-Control", "no-store")
	if err := page.Execute(w, struct {
		Columns            []string
		Groups             [][]Task
		Total              int
		Names              map[string]string
		Current            string
		Order              []int
		Done               int
		UI                 profileUI
		Rights             access
		People             map[string]string
		Description        string
		ArchiveChoices     []archiveChoice
		BoardBase          string
		BoardID            int
		BoardChoices       []boardChoice
		BoardTitle         string
		ArchiveCount       int
		ColumnArchiveCount int
		ProjectName        string
		OrderCSV           string
	}{columns, groups, total, names, r.PathValue("project"), order, order[len(order)-1], ui, rights, people, description, choices, boardBaseFor(r), boardID, boardChoices, boardTitle, archiveCount, columnArchiveCount, primary.name, columnCSV(order)}); err != nil {
		log.Print(err)
	}
}

func save(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if work != nil {
		return work.put(path, data)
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
		uiError(w, r, "Введи название от 1 до 50 символов", 400)
		return
	}
	id := len(b.columns)
	if raw := r.PostForm.Get("id"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || strconv.Itoa(n) != raw || !b.columnActive(n) {
			uiError(w, r, "Колонка не найдена", 404)
			return
		}
		id = n
	}
	for i, n := range b.columns {
		if !remove && i != id && strings.EqualFold(name, n) {
			if !b.columnActive(i) {
				uiError(w, r, "Имя занято архивной колонкой", 409)
				return
			}
			uiError(w, r, "На доске уже есть колонка с таким названием", 409)
			return
		}
	}
	if remove {
		b.columnTransition(w, r, r.PostForm.Get("id"), true)
		return
	}
	next := append([]string(nil), b.columns...)
	if id == len(next) {
		next = append(next, name)
	} else {
		next[id] = name
	}
	if err := save(b.path+".columns.json", next); err != nil {
		log.Print(err)
		uiError(w, r, "Не удалось сохранить колонки", 500)
		return
	}
	b.columns = next
	http.Redirect(w, r, boardBaseFor(r)+"#column-"+strconv.Itoa(id), 303)
}

func (b *Board) change(w http.ResponseWriter, r *http.Request, people map[string]string, creator profileUI) {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if err := r.ParseForm(); err != nil {
		uiError(w, r, "Ошибка формы", 400)
		return
	}
	var err error
	next := append([]Task(nil), b.tasks...)
	id := len(next) + 1
	if raw := r.PathValue("id"); raw != "" {
		id, err = strconv.Atoi(raw)
		if err != nil || id < 1 || id > len(next) || strconv.Itoa(id) != raw || next[id-1].ID != id || next[id-1].Archived {
			uiError(w, r, "Задача не найдена", 404)
			return
		}
	}
	if r.PostForm.Get("action") == "delete" {
		if !strings.HasSuffix(r.URL.Path, "/edit") {
			uiError(w, r, "Ошибка формы", 400)
			return
		}
		b.transition(w, r, true)
		return
	}
	col, err := strconv.Atoi(r.PostForm.Get("column"))
	if err != nil || !b.columnActive(col) {
		uiError(w, r, "Выбери колонку", 400)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/move") {
		next[id-1].Column = col
	} else {
		title := strings.TrimSpace(r.PostForm.Get("title"))
		desc := strings.TrimSpace(r.PostForm.Get("description"))
		if title == "" || utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(desc) > 1500 {
			uiError(w, r, "Проверь название и описание", 400)
			return
		}
		due := r.PostForm.Get("due")
		if day, err := time.Parse(time.DateOnly, due); due != "" && (err != nil || day.Year() < 1) {
			uiError(w, r, "Проверь дату выполнения", 400)
			return
		}
		task := Task{ID: id, Title: title, Description: desc, Column: col, Due: due}
		if id <= len(next) {
			task.CreationReceipt = next[id-1].CreationReceipt
			task.Position = next[id-1].Position
			task.TaskMetadata = next[id-1].TaskMetadata
			task.Files = append([]Attachment(nil), next[id-1].Files...)
		}
		assigned := map[string]bool{}
		for _, uid := range r.PostForm["assignees"] {
			if people[uid] == "" || assigned[uid] {
				uiError(w, r, "Проверь исполнителей и обнови доску", 409)
				return
			}
			assigned[uid] = true
			task.Assignees = append(task.Assignees, uid)
		}
		seen := make(map[string]bool)
		for _, key := range r.PostForm["labels"] {
			if _, ok := labels[key]; !ok || seen[key] {
				uiError(w, r, "Проверь выбранные метки", 400)
				return
			}
			seen[key] = true
			task.Labels = append(task.Labels, key)
		}
		if !b.attach(w, r, &task) {
			return
		}
		if id > len(next) {
			next = append(next, task)
		} else {
			next[id-1] = task
		}
	}
	if id > len(b.tasks) || b.tasks[id-1].Column != col {
		appendToColumn(next, id)
	}
	now := time.Now().UTC()
	var previous Task
	if id <= len(b.tasks) {
		previous = b.tasks[id-1]
	}
	next[id-1].AssignedAt = assignmentTimes(previous, next[id-1].Assignees, now.UnixMilli())
	if id > len(b.tasks) {
		next[id-1].CreationReceipt, _ = r.Context().Value(creationReceiptContext{}).(*creationReceipt)
		next[id-1].CreatedAt = &now
		if creator.ID != "" {
			next[id-1].AuthorID = creator.ID
			next[id-1].AuthorName = creator.Account
		}
	}
	next[id-1].UpdatedAt = &now
	if err := save(b.path, next); err != nil {
		log.Print(err)
		uiError(w, r, "Не удалось сохранить доску", 500)
		return
	}
	b.tasks = next
	location := boardBaseFor(r) + "#task-" + strconv.Itoa(id)
	if jsonTaskSave(r) {
		status := http.StatusOK
		if r.PathValue("id") == "" {
			status = http.StatusCreated
		}
		sendTaskJSON(w, status, map[string]string{"location": location})
		return
	}
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func loadWorkspace(dir, account string) (*Workspace, error) {
	if work != nil {
		return readWorkspace(dir, account)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return readWorkspace(dir, account)
}
func readWorkspace(dir, account string) (*Workspace, error) {
	s := &Workspace{dir: dir, account: account}
	if err := s.readProfile(); err != nil {
		return nil, err
	}
	names := []string{"Мой проект"}
	if raw, err := readDocument(dir + "projects.json"); err == nil {
		if json.Unmarshal(raw, &names) != nil || len(names) == 0 {
			return nil, errors.New("Проверьте список проектов")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	for i, name := range names {
		b := s.newBoard(name, i)
		if err := b.loadArchive(); err != nil {
			return nil, err
		}
		if b.archived {
			s.boards = append(s.boards, b)
			continue
		}
		if err := b.loadDescription(); err != nil {
			return nil, err
		}
		if err := b.loadContent(); err != nil {
			return nil, err
		}
		if err := b.loadChildren(); err != nil {
			return nil, err
		}
		s.boards = append(s.boards, b)
	}
	return s, nil
}

func main() {
	a := startWorkspace()
	db, err := registerResourceCatalog(http.DefaultServeMux, a)
	if err != nil {
		log.Fatal(err)
	}
	if db != nil {
		defer db.Close()
	}
	a.web, err = configureWebOAuth(db)
	if err != nil {
		log.Fatal(err)
	}
	if a.web != nil {
		defer a.web.db.Close()
		baseURL = a.web.issuer
	}
	closePG, err := registerPGCore(http.DefaultServeMux)
	if err != nil {
		log.Fatal(err)
	}
	defer closePG()
	registerNestedBoardRoutes(a)
	http.Handle("GET /{$}", http.RedirectHandler("/projects", 302))
	http.HandleFunc("GET /projects/{project}", a.board)
	http.HandleFunc("GET /projects", a.projectHome)
	http.HandleFunc("GET /projects/catalog", a.projectCatalog)
	http.HandleFunc("POST /projects/{project}/archive", a.board)
	http.HandleFunc("POST /projects", a.board)
	http.HandleFunc("POST /projects/{project}/columns", a.board)
	http.HandleFunc("POST /projects/{project}/description", a.board)
	http.HandleFunc("POST /projects/{project}/rename", a.board)
	http.HandleFunc("GET /board.css", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "board.css") })
	http.HandleFunc("POST /projects/{project}/tasks", a.board)
	http.HandleFunc("GET /projects/{project}/tasks/{id}/files/{file}", a.download)
	http.HandleFunc("POST /projects/{project}/tasks/{id}/edit", a.board)
	http.HandleFunc("POST /projects/{project}/tasks/{id}/move", a.board)
	log.Println(baseURL)
	handler := http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if work == nil {
			a.serve(w, r)
		} else {
			work.serve(a, w, r)
		}
	}))
	if os.Getenv("TASKCLOUD_TUNNEL") == "1" {
		if a.web == nil || work == nil || host != "127.0.0.1:18785" {
			log.Fatal("invalid tunnel configuration")
		}
		a.web.client.Transport = tunnelAuthTransport{a.web.issuer}
		handler = tunnelHandler(a.web.issuer, handler)
	}
	server := &http.Server{Addr: host, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 90 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(server.ListenAndServe())
}
