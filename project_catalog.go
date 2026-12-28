package main

import (
	"log"
	"net/http"
	"sort"
	"strings"
)

type catalogProject struct {
	Key, Name, Description, Role string
	Shared                       bool
	Boards                       []boardChoice
}

var catalogPage = templates("project_catalog.html", nil)

func (a *auth) projectCatalog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.mu.Lock()
	s := a.spaces["local"]
	if id := readCookie(r, "session_id"); id != "" {
		s = a.sessions[id].space
	}
	if s == nil {
		a.mu.Unlock()
		cookie(w, "session_id", "", -1)
		http.Redirect(w, r, "/login", 303)
		return
	}
	ui := s.ui()
	projects := make([]catalogProject, 0)
	for key := range a.projects(s) {
		target, i, t := a.resolve(s, key)
		if target == nil {
			continue
		}
		target.mu.Lock()
		b := target.boards[i]
		// Board links must carry the owner's stable key even in a shared workspace.
		req := r.Clone(r.Context())
		req.SetPathValue("project", key)
		projects = append(projects, catalogProject{Key: key, Name: b.name, Description: b.description, Role: t.Members[s.user()].Role, Shared: target != s, Boards: b.choices(req, ui)})
		target.mu.Unlock()
	}
	a.mu.Unlock()
	sort.Slice(projects, func(i, j int) bool {
		x, y := projects[i], projects[j]
		if x.Shared != y.Shared {
			return !x.Shared
		}
		a, b := strings.ToLower(x.Name), strings.ToLower(y.Name)
		if a != b {
			return a < b
		}
		return x.Key < y.Key
	})
	if err := catalogPage.Execute(w, struct {
		UI       profileUI
		Projects []catalogProject
	}{ui, projects}); err != nil {
		log.Print(err)
	}
}
