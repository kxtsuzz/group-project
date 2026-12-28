package main

import "sort"

// Legacy records have zero position. Their historical order is ascending task ID.
func sortColumnTasks(tasks []Task) {
	sort.Slice(tasks, func(i, j int) bool {
		a, b := tasks[i], tasks[j]
		if a.Position == b.Position {
			return a.ID < b.ID
		}
		return a.Position < b.Position
	})
}

// Only update the destination column in the pending snapshot, leaving stable IDs intact.
func appendToColumn(tasks []Task, id int) {
	col := tasks[id-1].Column
	var peers []Task
	for _, t := range tasks {
		if t.ID != 0 && t.ID != id && !t.Archived && t.Column == col {
			peers = append(peers, t)
		}
	}
	sortColumnTasks(peers)
	for i, t := range peers {
		tasks[t.ID-1].Position = i + 1
	}
	tasks[id-1].Position = len(peers) + 1
}
