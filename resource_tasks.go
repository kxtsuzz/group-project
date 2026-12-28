package main

import (
	"context"
	"database/sql"
	"kanban/internal/authkeys"
	"kanban/internal/authusers"
	"kanban/internal/resourceapi"
	"net/http"
	"strconv"
	"strings"
)

func newResourceAPI(issuer string, db *sql.DB, a *auth) http.Handler {
	catalog := newResourceCatalog(issuer, db, a)
	tasks := resourceapi.NewTasks(issuer, authkeys.Store{DB: db}, authusers.Store{DB: db}, a.resourceRead, a.resourceWrite)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/projects" {
			catalog.ServeHTTP(w, r)
		} else {
			tasks.ServeHTTP(w, r)
		}
	})
}
func (a *auth) withResourceBoard(ctx context.Context, provider, id, project, board string, fn func(*Workspace, *Board, profileUI, access, map[string]string) error) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if provider != "github" && provider != "yandex" || id == "" {
		return resourceapi.Fault{Status: 403, Code: "forbidden"}
	}
	// Require an existing registered owner's opaque key; do not look up the anonymous local workspace.
	who, num, ok := strings.Cut(project, "-")
	idx, e := strconv.Atoi(num)
	if !ok || len(who) != 64 || strings.Trim(who, "0123456789abcdef") != "" || e != nil || idx < 0 || strconv.Itoa(idx) != num || board == "" {
		return resourceapi.Fault{Status: 404, Code: "not_found"}
	}
	uid := legacyWorkspaceID(provider, id)
	a.mu.Lock()
	defer a.mu.Unlock()
	s, e := a.resourceWorkspace(uid)
	if e != nil {
		return e
	}
	target, i, t := a.resolve(s, project)
	if target == nil {
		return resourceapi.Fault{Status: 404, Code: "not_found"}
	}
	member := t.Members[uid]
	switch member.Role {
	case owner, admin, editor, viewer:
	default:
		return resourceapi.Fault{Status: 404, Code: "not_found"}
	}
	target.mu.Lock()
	defer target.mu.Unlock()
	b, _, ok := target.boards[i].boardByPath(board)
	if !ok {
		return resourceapi.Fault{Status: 404, Code: "not_found"}
	}
	people := map[string]string{}
	for k, v := range t.Members {
		if k != "" && permissions(v.Role).Edit {
			people[k] = v.Name
		}
	}
	ui := s.ui()
	ui.ID = uid
	if name := resourceapi.PrincipalName(ctx); name != "" {
		ui.Account = name
	} else if ui.Account == uid {
		ui.Account = ""
	}
	return fn(target, b, ui, permissions(member.Role), people)
}
func resourceRecord(t Task, pos int, people map[string]string) resourceapi.TaskRecord {
	row := resourceapi.TaskRecord{ID: t.ID, Title: t.Title, Description: t.Description, Column: t.Column, Position: pos, Due: t.Due, Labels: append([]string{}, t.Labels...), Assignees: append([]string{}, t.Assignees...), AuthorID: t.AuthorID, AuthorName: t.AuthorName, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Files: []resourceapi.FileRecord{}}
	for _, id := range t.Assignees {
		if name := people[id]; name != "" {
			if row.AssigneeNames == nil {
				row.AssigneeNames = map[string]string{}
			}
			row.AssigneeNames[id] = name
		}
	}
	for _, f := range t.Files {
		row.Files = append(row.Files, resourceapi.FileRecord{ID: f.ID, Name: f.Name, Size: f.Size})
	}
	return row
}
func toTaskRecord(b *Board, t Task, people map[string]string) resourceapi.TaskRecord {
	var group []Task
	for _, v := range b.tasks {
		if v.ID != 0 && !v.Archived && v.Column == t.Column {
			group = append(group, v)
		}
	}
	sortColumnTasks(group)
	for j, v := range group {
		if v.ID == t.ID {
			return resourceRecord(t, j+1, people)
		}
	}
	return resourceRecord(t, 0, people)
}
func (a *auth) resourceRead(ctx context.Context, provider, id, project, board, task string) ([]resourceapi.TaskRecord, error) {
	var rows []resourceapi.TaskRecord
	e := a.withResourceBoard(ctx, provider, id, project, board, func(_ *Workspace, b *Board, _ profileUI, _ access, people map[string]string) error {
		if task != "" {
			i, e := strconv.Atoi(task)
			if e != nil || strconv.Itoa(i) != task || i < 1 || i > len(b.tasks) || b.tasks[i-1].ID != i || b.tasks[i-1].Archived || !b.columnActive(b.tasks[i-1].Column) {
				return resourceapi.Fault{Status: 404, Code: "not_found"}
			}
			rows = append(rows, toTaskRecord(b, b.tasks[i-1], people))
			return nil
		}
		groups := make(map[int][]Task)
		for _, v := range b.tasks {
			if v.ID != 0 && !v.Archived && b.columnActive(v.Column) {
				groups[v.Column] = append(groups[v.Column], v)
			}
		}
		for _, col := range b.effectiveOrder() {
			group := groups[col]
			sortColumnTasks(group)
			for j, v := range group {
				rows = append(rows, resourceRecord(v, j+1, people))
			}
		}
		return nil
	})
	return rows, e
}
