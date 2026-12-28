package main

import (
	"html/template"
	"log"
	"net/http"
	"strconv"
)

var taskDetailPage = templates("task_detail.html", template.FuncMap{"labels": func() map[string]string { return labels }})

type taskDetailView struct {
	UI                                             profileUI
	Rights                                         access
	BoardBase, BoardTitle, ProjectName, ColumnName string
	Task                                           Task
	Position                                       int
	People                                         map[string]string
}

// Caller has already resolved project membership and the selected board, and holds its mutex.
func (b *Board) detailFor(raw string, ui profileUI, rights access, base, title, project string, people map[string]string) (taskDetailView, bool) {
	i, e := strconv.Atoi(raw)
	if e != nil || strconv.Itoa(i) != raw || i < 1 || i > len(b.tasks) {
		return taskDetailView{}, false
	}
	task := b.tasks[i-1]
	if task.ID != i || task.Archived || !b.columnActive(task.Column) {
		return taskDetailView{}, false
	}
	var group []Task
	for _, peer := range b.tasks {
		if peer.ID > 0 && !peer.Archived && peer.Column == task.Column {
			group = append(group, peer)
		}
	}
	sortColumnTasks(group)
	for j, v := range group {
		if v.ID == i {
			return taskDetailView{ui, rights, base, title, project, ui.Column(task.Column, b.columns[task.Column]), task, j + 1, people}, true
		}
	}
	return taskDetailView{}, false
}
func renderTaskDetail(w http.ResponseWriter, v taskDetailView) {
	w.Header().Set("Cache-Control", "no-store")
	if err := taskDetailPage.Execute(w, v); err != nil {
		log.Print(err)
	}
}
