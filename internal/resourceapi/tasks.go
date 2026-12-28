package resourceapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Fault struct {
	Status int
	Code   string
}

func (f Fault) Error() string { return f.Code }
func sendFault(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

type TaskInput struct {
	ExpectedUpdate          string `json:"-"`
	IdempotencyKey          string `json:"-"`
	Title, Description, Due *string
	Column                  *int
	Labels, Assignees       *[]string
}
type FileRecord struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}
type TaskRecord struct {
	ID            int               `json:"id"`
	Title         string            `json:"title"`
	Description   string            `json:"description"`
	Column        int               `json:"column"`
	Position      int               `json:"position"`
	Due           string            `json:"due"`
	Labels        []string          `json:"labels"`
	AssigneeNames map[string]string `json:"assignee_names,omitempty"`
	Assignees     []string          `json:"assignees"`
	AuthorID      string            `json:"author_id"`
	AuthorName    string            `json:"author_name"`
	CreatedAt     *time.Time        `json:"created_at"`
	UpdatedAt     *time.Time        `json:"updated_at"`
	Files         []FileRecord      `json:"files"`
}
type TaskRead func(context.Context, string, string, string, string, string) ([]TaskRecord, error)

func TaskVersion(t *time.Time) string {
	if t == nil {
		return `"initial"`
	}
	return strconv.Quote(t.Format(time.RFC3339Nano))
}

type TaskWrite func(context.Context, string, string, string, string, string, string, TaskInput) (TaskRecord, error)

func parseTask(r *http.Request, w http.ResponseWriter, op string) (TaskInput, error) {
	var in TaskInput
	bad := Fault{400, "invalid_request"}
	if v := r.Header.Values("If-Match"); len(v) > 0 {
		if op != "edit" || len(v) != 1 || len(v[0]) < 3 || v[0][0] != '"' || v[0][len(v[0])-1] != '"' {
			return in, bad
		}
		in.ExpectedUpdate = v[0]
	}
	if vs := r.Header.Values("Idempotency-Key"); len(vs) > 0 {
		if op != "create" || len(vs) != 1 || len(vs[0]) == 0 || len(vs[0]) > 128 {
			return in, bad
		}
		for _, c := range vs[0] {
			if c < 33 || c > 126 || c == ',' {
				return in, bad
			}
		}
		in.IdempotencyKey = vs[0]
	}
	mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(r.Header.Values("Content-Type")) != 1 || e != nil || mt != "application/json" {
		return in, Fault{415, "unsupported_media_type"}
	}
	buf, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
	if e != nil {
		var big *http.MaxBytesError
		if errors.As(e, &big) {
			return in, Fault{413, "too_large"}
		}
		return in, bad
	}
	if !utf8.Valid(buf) {
		return in, bad
	}
	d := json.NewDecoder(bytes.NewReader(buf))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return in, bad
	}
	seen := map[string]bool{}
	for d.More() {
		v, e := d.Token()
		k, ok := v.(string)
		if !ok || e != nil || seen[k] {
			return in, bad
		}
		seen[k] = true
		var field any
		switch k {
		case "title":
			field = &in.Title
		case "description":
			field = &in.Description
		case "due":
			field = &in.Due
		case "column":
			field = &in.Column
		case "labels":
			field = &in.Labels
		case "assignees":
			field = &in.Assignees
		default:
			return in, bad
		}
		var data json.RawMessage
		if d.Decode(&data) != nil || string(data) == "null" || json.Unmarshal(data, field) != nil {
			return in, bad
		}
	}
	end, e := d.Token()
	if e != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF || len(seen) == 0 {
		return in, bad
	}
	if op == "move" && (len(seen) != 1 || in.Column == nil) || op == "create" && (in.Title == nil || in.Column == nil) {
		return in, bad
	}
	return in, nil
}
func NewTasks(issuer string, keys Keys, users Users, read TaskRead, write TaskWrite) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/api/v1/projects/")
		p := strings.Split(rest, "/")
		if !ok || len(p) < 4 || len(p) > 6 || p[0] == "" || strings.Contains(rest, "%") || p[1] != "boards" || p[3] != "tasks" {
			sendFault(w, 404, "not_found")
			return
		}
		canonical := func(s string, min int) bool {
			n, e := strconv.Atoi(s)
			return e == nil && n >= min && strconv.Itoa(n) == s
		}
		if !canonical(p[2], 0) {
			sendFault(w, 404, "not_found")
			return
		}
		task := ""
		op := "create"
		allow := "GET, POST"
		if len(p) >= 5 {
			task = p[4]
			if !canonical(task, 1) {
				sendFault(w, 404, "not_found")
				return
			}
			op = "edit"
			allow = "GET, PATCH"
		}
		if len(p) == 6 {
			if p[5] != "move" {
				sendFault(w, 404, "not_found")
				return
			}
			op = "move"
			allow = "POST"
		}
		if !(r.Method == "GET" && op != "move" || op == "edit" && r.Method == "PATCH" || op != "edit" && r.Method == "POST") {
			w.Header().Set("Allow", allow)
			sendFault(w, 405, "method_not_allowed")
			return
		}
		authenticated(issuer, keys, users, func(w http.ResponseWriter, r *http.Request, ctx context.Context, provider, uid string) {
			fail := func(e error) {
				var f Fault
				if errors.As(e, &f) {
					sendFault(w, f.Status, f.Code)
				} else {
					sendFault(w, 500, "server_error")
				}
			}
			if r.Method == "GET" && op != "move" {
				rows, e := read(ctx, provider, uid, p[0], p[2], task)
				if e != nil {
					fail(e)
					return
				}
				if task != "" {
					if len(rows) != 1 {
						sendFault(w, 404, "not_found")
						return
					}
					w.Header().Set("ETag", TaskVersion(rows[0].UpdatedAt))
					_ = json.NewEncoder(w).Encode(rows[0])
					return
				}
				if rows == nil {
					rows = []TaskRecord{}
				}
				_ = json.NewEncoder(w).Encode(map[string][]TaskRecord{"tasks": rows})
				return
			}
			in, e := parseTask(r, w, op)
			if e != nil {
				fail(e)
				return
			}
			row, e := write(ctx, provider, uid, p[0], p[2], task, op, in)
			if e != nil {
				fail(e)
				return
			}
			if op == "create" {
				w.WriteHeader(201)
			}
			_ = json.NewEncoder(w).Encode(row)
		}).ServeHTTP(w, r)
	})
}
