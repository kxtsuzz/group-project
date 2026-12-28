package main

import (
	"testing"
	"time"
)

func TestCatalogColumns(t *testing.T) {
	b := &Board{columns: []string{"Inbox", "Private", "Done", "Next"}, orderPreference: []int{3, 0}, archivedColumns: map[int]time.Time{1: time.Now()}}
	c := catalogBoard(b, 1, "Board").Columns
	if len(c) != 3 || c[0].ID != 3 || c[1].Name != "Inbox" || c[2].ID != 2 {
		t.Fatal(c)
	}
}
