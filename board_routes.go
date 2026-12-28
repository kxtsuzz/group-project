package main

import (
	"net/http"
	"strconv"
	"strings"
)

func registerNestedBoardRoutes(a *auth) {
	const boards = "/projects/{project}/boards"
	const board = boards + "/{board}"
	for _, prefix := range []string{"/projects/{project}", board} {
		http.HandleFunc("POST "+prefix+"/columns/order", a.board)
		http.HandleFunc("GET "+prefix+"/columns/archived", a.board)
		http.HandleFunc("POST "+prefix+"/columns/{column}/archive", a.board)
		http.HandleFunc("POST "+prefix+"/columns/{column}/restore", a.board)
		http.HandleFunc("GET "+prefix+"/tasks/archived", a.board)
		http.HandleFunc("GET "+prefix+"/tasks/{id}", a.board)
		http.HandleFunc("POST "+prefix+"/tasks/{id}/archive", a.board)
		http.HandleFunc("POST "+prefix+"/tasks/{id}/restore", a.board)
	}
	http.HandleFunc("POST "+boards, a.board)
	http.HandleFunc("GET "+board, a.board)
	for _, suffix := range []string{"/columns", "/tasks", "/tasks/{id}/edit", "/tasks/{id}/move"} {
		http.HandleFunc("POST "+board+suffix, a.board)
	}
	http.HandleFunc("GET "+board+"/tasks/{id}/files/{file}", a.download)
}

// Caller holds a.mu. Only replace the project segment; keep the selected board or attachment.
func redirectProjectAlias(w http.ResponseWriter, r *http.Request, s *Workspace) bool {
	if s == nil || s.account == "" || r.Method != http.MethodGet {
		return false
	}
	i, err := strconv.Atoi(r.PathValue("project"))
	if err != nil || i < 0 || i >= len(s.boards) || s.boards[i].archived {
		return false
	}
	parts := strings.SplitN(r.URL.EscapedPath(), "/", 4)
	if len(parts) < 3 {
		return false
	}
	parts[2] = s.key(i)
	dest := strings.Join(parts, "/")
	if r.URL.RawQuery != "" {
		dest += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, dest, http.StatusFound)
	return true
}
