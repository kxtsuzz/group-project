package main

import (
	"net/http"
	"os"
	"sort"
	"strings"
)

var projectsEmptyPage = templates("projects_empty.html", nil)

func (a *auth) teamOwner(who string, t team) *Workspace {
	if who == "" || strings.ContainsAny(who, "/\\:") || who == "." || who == ".." || t.Members[who].Role != owner {
		return nil
	}
	if ws := a.spaces[who]; ws != nil {
		return ws
	}
	dir := "data/users/" + who + "/"
	if work == nil {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return nil
		}
	}
	ws, err := readWorkspace(dir, t.Members[who].Name)
	if err != nil {
		return nil
	}
	a.spaces[who] = ws
	return ws
}
func (a *auth) projectHome(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.spaces["local"]
	if id := readCookie(r, "session_id"); id != "" {
		s = a.sessions[id].space
	}
	if s == nil {
		cookie(w, "session_id", "", -1)
		http.Redirect(w, r, "/login", 303)
		return
	}
	for i, b := range s.boards {
		if !b.archived {
			http.Redirect(w, r, "/projects/"+s.key(i), 302)
			return
		}
	}
	keys := []string{}
	for k := range a.projects(s) {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		http.Redirect(w, r, "/projects/"+keys[0], 302)
		return
	}
	projectsEmptyPage.Execute(w, s.ui())
}
