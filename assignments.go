package main

import (
	"kanban/internal/resourceapi"
	"slices"
)

// Keep the original timestamp on ordinary edits. Older cards without a timestamp
// must not generate a notification just because someone edits their description.
func assignmentTimes(old Task, people []string, now int64) map[string]int64 {
	var out map[string]int64
	for _, id := range people {
		at := old.AssignedAt[id]
		if !slices.Contains(old.Assignees, id) {
			at = now
		}
		if at > 0 {
			if out == nil {
				out = make(map[string]int64)
			}
			out[id] = at
		}
	}
	return out
}

func (b *Board) assignmentsFor(uid string) []resourceapi.Assignment {
	var out []resourceapi.Assignment
	for _, t := range b.tasks {
		at := t.AssignedAt[uid]
		if at > 0 && !t.Archived && b.columnActive(t.Column) && slices.Contains(t.Assignees, uid) {
			out = append(out, resourceapi.Assignment{ID: t.ID, Title: t.Title, Due: t.Due, At: at})
		}
	}
	return out
}
