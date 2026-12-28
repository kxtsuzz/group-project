package main

import (
	"context"
	"kanban/internal/resourceapi"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// writeReceipt keeps only the ordinary form handler's status: no redirect target,
// translated error, or datastore detail crosses into the resource API contract.
type writeReceipt struct {
	h    http.Header
	code int
}

func (w *writeReceipt) Header() http.Header { return w.h }
func (w *writeReceipt) WriteHeader(n int) {
	if w.code == 0 {
		w.code = n
	}
}
func (w *writeReceipt) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = 200
	}
	return len(p), nil
}

func (a *auth) resourceWrite(ctx context.Context, provider, id, project, board, task, op string, v resourceapi.TaskInput) (out resourceapi.TaskRecord, err error) {
	err = a.withResourceBoard(ctx, provider, id, project, board, func(_ *Workspace, b *Board, actor profileUI, rights access, people map[string]string) error {
		if !rights.Edit {
			return resourceapi.Fault{Status: 403, Code: "forbidden"}
		}
		n, e := writeTaskThroughBoard(ctx, b, actor, people, task, op, v)
		if e != nil {
			return e
		}
		out = toTaskRecord(b, b.tasks[n-1], people)
		return nil
	})
	return
}

func writeTaskThroughBoard(ctx context.Context, b *Board, actor profileUI, people map[string]string, task, op string, v resourceapi.TaskInput) (int, error) {
	invalid := resourceapi.Fault{Status: 400, Code: "invalid_request"}
	values := url.Values{}
	path := "/tasks"
	n := len(b.tasks) + 1
	switch op {
	case "create":
		if task != "" || v.Title == nil || v.Column == nil {
			return 0, invalid
		}
		var prior int
		var e error
		ctx, prior, e = prepareCreation(ctx, b, actor.ID, v)
		if e != nil || prior != 0 {
			return prior, e
		}
	case "edit", "move":
		num, e := strconv.Atoi(task)
		if e != nil || num < 1 || num > len(b.tasks) || strconv.Itoa(num) != task || b.tasks[num-1].ID != num || b.tasks[num-1].Archived || !b.columnActive(b.tasks[num-1].Column) {
			return 0, resourceapi.Fault{Status: 404, Code: "not_found"}
		}
		n = num
		old := b.tasks[n-1]
		if v.ExpectedUpdate != "" && v.ExpectedUpdate != resourceapi.TaskVersion(old.UpdatedAt) {
			return 0, resourceapi.Fault{Status: 412, Code: "task_changed"}
		}
		path += "/" + task + "/" + op
		if op == "move" {
			if v.Column == nil || v.Title != nil || v.Description != nil || v.Due != nil || v.Labels != nil || v.Assignees != nil {
				return 0, invalid
			}
		} else {
			if v.Column == nil && v.Title == nil && v.Description == nil && v.Due == nil && v.Labels == nil && v.Assignees == nil {
				return 0, invalid
			}
			values.Set("column", strconv.Itoa(old.Column))
			values.Set("title", old.Title)
			values.Set("description", old.Description)
			values.Set("due", old.Due)
			values["labels"] = old.Labels
			values["assignees"] = old.Assignees
			// An omitted assignee list is not a new assignment. Preserve its existing IDs
			// when a former member has left, without admitting them in an explicit edit.
			if v.Assignees == nil && len(old.Assignees) > 0 {
				allowed := make(map[string]string, len(people)+len(old.Assignees))
				for k, name := range people {
					allowed[k] = name
				}
				for _, k := range old.Assignees {
					if allowed[k] == "" {
						allowed[k] = "existing"
					}
				}
				people = allowed
			}
		}
	default:
		return 0, invalid
	}
	if v.Column != nil {
		values.Set("column", strconv.Itoa(*v.Column))
	}
	if v.Title != nil {
		values.Set("title", *v.Title)
	}
	if v.Description != nil {
		values.Set("description", *v.Description)
	}
	if v.Due != nil {
		values.Set("due", *v.Due)
	}
	if v.Labels != nil {
		values["labels"] = *v.Labels
	}
	if v.Assignees != nil {
		values["assignees"] = *v.Assignees
	}
	r, e := http.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(values.Encode()))
	if e != nil {
		return 0, invalid
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if task != "" {
		r.SetPathValue("id", task)
	}
	w := &writeReceipt{h: make(http.Header)}
	b.change(w, r, people, actor)
	switch w.code {
	case 303:
		return n, nil
	case 400:
		return 0, invalid
	case 404:
		return 0, resourceapi.Fault{Status: 404, Code: "not_found"}
	case 409:
		return 0, resourceapi.Fault{Status: 409, Code: "conflict"}
	default:
		return 0, resourceapi.Fault{Status: 500, Code: "server_error"}
	}
}
