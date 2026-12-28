package main

import (
	"testing"
	"time"
)

func TestAssignmentVisibility(t *testing.T) {
	old := Task{ID: 1, Assignees: []string{"legacy", "keep"}, AssignedAt: map[string]int64{"keep": 100}}
	task := Task{ID: 1, Assignees: []string{"keep", "legacy", "new"}}
	task.AssignedAt = assignmentTimes(old, task.Assignees, 200)
	if task.AssignedAt["legacy"] != 0 || task.AssignedAt["new"] != 200 || task.AssignedAt["keep"] != 100 {
		t.Fatal(task.AssignedAt)
	}
	b := Board{columns: []string{"Active"}, tasks: []Task{task}}
	if len(b.assignmentsFor("other")) != 0 || len(b.assignmentsFor("new")) != 1 {
		t.Fatal("assignment isolation")
	}
	removed := Task{Assignees: []string{"keep"}}
	removed.AssignedAt = assignmentTimes(task, removed.Assignees, 300)
	if assignmentTimes(removed, task.Assignees, 400)["new"] != 400 {
		t.Fatal("reassignment")
	}
	b.tasks[0].Archived = true
	if len(b.assignmentsFor("new")) != 0 {
		t.Fatal("archived task")
	}
	b.tasks[0].Archived = false
	b.archivedColumns = map[int]time.Time{0: time.Now()}
	if len(b.assignmentsFor("new")) != 0 {
		t.Fatal("archived column")
	}
}
