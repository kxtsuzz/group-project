package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"kanban/internal/pgcore"
	"kanban/internal/resourceapi"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type pgBoardStore interface {
	List(context.Context, string, string, int) ([]pgcore.Task, error)
	Create(context.Context, string, string, int, string, int) (pgcore.Task, error)
	Move(context.Context, string, string, int, int, int) (pgcore.Task, error)
}

var pgBoardHTML = template.Must(template.New("board").Parse(`<!doctype html><html lang="{{if .EN}}en{{else}}ru{{end}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>TaskCloud · PostgreSQL</title><style>body{max-width:48rem;margin:2rem auto;padding:0 1rem;font:1rem system-ui;overflow-wrap:anywhere}li{padding:.5rem 0}</style></head><body><main><h1>{{if .EN}}Board{{else}}Доска{{end}} {{.Board}}</h1><p>{{if .EN}}Project{{else}}Проект{{end}}: {{.Project}}</p><ul>{{range .Tasks}}<li id="task-{{.ID}}"><b>№ {{.ID}} · {{.Title}}</b><br>{{if $.EN}}Column{{else}}Колонка{{end}}: {{.Column}} · {{if $.EN}}Position{{else}}Позиция{{end}}: {{.Position}}</li>{{else}}<li>{{if .EN}}No cards yet{{else}}Пока нет карточек{{end}}</li>{{end}}</ul></main></body></html>`))

func pgInput(r *http.Request, w http.ResponseWriter, create bool) (string, int, bool) {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return "", 0, false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	start, e := d.Token()
	if e != nil || start != json.Delim('{') {
		return "", 0, false
	}
	var title *string
	var col *int
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return "", 0, false
		}
		switch k {
		case "title":
			if !create || title != nil || d.Decode(&title) != nil || title == nil {
				return "", 0, false
			}
		case "column":
			if col != nil || d.Decode(&col) != nil || col == nil {
				return "", 0, false
			}
		default:
			return "", 0, false
		}
	}
	if _, e := d.Token(); e != nil || d.Decode(new(any)) != io.EOF || col == nil || *col < 0 || create && title == nil {
		return "", 0, false
	}
	if title == nil {
		return "", *col, true
	}
	return *title, *col, true
}
func newPGCoreHTTP(issuer string, keys resourceapi.Keys, users resourceapi.Users, store pgBoardStore) http.Handler {
	mux := http.NewServeMux()
	handle := func(html bool, op string) http.Handler {
		return resourceapi.WithVerifiedSubject(issuer, keys, users, func(w http.ResponseWriter, r *http.Request, ctx context.Context, sub string) {
			w.Header().Set("Cache-Control", "no-store")
			fail := func(n int, code string) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(n)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
			}
			board, e := strconv.Atoi(r.PathValue("board"))
			if e != nil || board < 0 || strconv.Itoa(board) != r.PathValue("board") {
				fail(404, "not_found")
				return
			}
			project := r.PathValue("project")
			var rows []pgcore.Task
			var task pgcore.Task
			switch op {
			case "list":
				rows, e = store.List(ctx, sub, project, board)
			case "create", "move":
				t, col, ok := pgInput(r, w, op == "create")
				if !ok {
					fail(400, "invalid_request")
					return
				}
				if op == "create" {
					task, e = store.Create(ctx, sub, project, board, t, col)
				} else {
					id, er := strconv.Atoi(r.PathValue("task"))
					if er != nil || id <= 0 || strconv.Itoa(id) != r.PathValue("task") {
						fail(404, "not_found")
						return
					}
					task, e = store.Move(ctx, sub, project, board, id, col)
				}
			}
			if e != nil {
				switch {
				case errors.Is(e, pgcore.ErrNotFound):
					fail(404, "not_found")
				case errors.Is(e, pgcore.ErrForbidden):
					fail(403, "forbidden")
				case errors.Is(e, pgcore.ErrInvalid):
					fail(400, "invalid_request")
				default:
					fail(500, "server_error")
				}
				return
			}
			if html {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				lang := readCookie(r, "language")
				en := lang == "en" || lang == "" && strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "en")
				_ = pgBoardHTML.Execute(w, struct {
					Project string
					Board   int
					Tasks   []pgcore.Task
					EN      bool
				}{project, board, rows, en})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if op == "list" {
				if rows == nil {
					rows = []pgcore.Task{}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"tasks": rows})
				return
			}
			if op == "create" {
				w.WriteHeader(201)
			}
			_ = json.NewEncoder(w).Encode(task)
		})
	}
	const api = "/api/pg/v1/projects/{project}/boards/{board}/tasks"
	mux.Handle("GET /pg/projects/{project}/boards/{board}", handle(true, "list"))
	mux.Handle("GET "+api, handle(false, "list"))
	mux.Handle("POST "+api, handle(false, "create"))
	mux.Handle("POST "+api+"/{task}/move", handle(false, "move"))
	return mux
}

// An existing, explicitly provisioned pgcore database is required. Startup does not seed or migrate it.
func registerPGCore(mux *http.ServeMux) (func(), error) {
	dsn, ok := os.LookupEnv("TASKCLOUD_PGCORE_DSN")
	if !ok {
		return func() {}, nil
	}
	issuer := os.Getenv("TASKCLOUD_RESOURCE_ISSUER")
	authDSN := os.Getenv("TASKCLOUD_RESOURCE_AUTH_DSN")
	if dsn == "" || authDSN == "" || !authsessions.ValidIssuer(issuer) {
		return nil, errors.New("invalid PostgreSQL board configuration")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		return nil, errors.New("invalid PostgreSQL board database")
	}
	adb, e := sql.Open("postgres", authDSN)
	if e != nil {
		db.Close()
		return nil, errors.New("invalid authorization database")
	}
	for _, pool := range []*sql.DB{db, adb} {
		pool.SetMaxOpenConns(8)
		pool.SetConnMaxIdleTime(5 * time.Minute)
	}
	h := newPGCoreHTTP(issuer, authkeys.Store{DB: adb}, authusers.Store{DB: adb}, pgcore.Store{DB: db})
	mux.Handle("/pg/projects/", h)
	mux.Handle("/api/pg/v1/projects/", h)
	return func() { db.Close(); adb.Close() }, nil
}
