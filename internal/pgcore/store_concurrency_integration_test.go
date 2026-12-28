package pgcore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Verify two independent database sessions against an isolated namespace. No
// fallback to a runtime DSN, user data directory, or public schema is allowed.
func TestPostgresConcurrentBoardWriters(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires an explicit disposable PostgreSQL database")
	}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		t.Fatal(err)
	}
	ns := "tc_pgcore_" + hex.EncodeToString(salt[:])
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, e := url.Parse(dsn)
		if e != nil {
			t.Fatal("invalid test DSN")
		}
		q := u.Query()
		q.Set("search_path", ns)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + ns
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	open := func() *sql.DB {
		t.Helper()
		db, e := sql.Open("postgres", dsn)
		if e != nil {
			t.Fatal("test connection failed")
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	d0, d1 := open(), open()
	if _, e := d0.ExecContext(ctx, "CREATE SCHEMA "+ns); e != nil {
		t.Fatal("could not create unique test schema")
	}
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		for _, tbl := range []string{"pgcore_tasks", "pgcore_columns", "pgcore_boards", "pgcore_members", "pgcore_projects"} {
			if _, e := d0.ExecContext(c, "DROP TABLE IF EXISTS "+ns+"."+tbl+" RESTRICT"); e != nil {
				t.Errorf("cleanup %s: %v", tbl, e)
				return
			}
		}
		if _, e := d0.ExecContext(c, "DROP SCHEMA "+ns+" RESTRICT"); e != nil {
			t.Errorf("cleanup schema: %v", e)
		}
	})
	pids := map[int]bool{}
	for _, db := range []*sql.DB{d0, d1} {
		var schema string
		var pid int
		if e := db.QueryRowContext(ctx, "select current_schema(),pg_backend_pid()").Scan(&schema, &pid); e != nil || schema != ns || pids[pid] {
			t.Fatal("two independent sessions in the same test schema required")
		}
		pids[pid] = true
	}
	a, b := Store{DB: d0}, Store{DB: d1}
	if e := a.Initialize(ctx); e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{
		"INSERT INTO pgcore_projects(project_id,name) VALUES ('proj','Project')",
		"INSERT INTO pgcore_members(project_id,user_id,role) VALUES ('proj','alice','owner'),('proj','bob','editor')",
		"INSERT INTO pgcore_boards(project_id,board_id,name) VALUES ('proj',0,'Main'),('proj',1,'Other')",
		"INSERT INTO pgcore_columns(project_id,board_id,column_id,name) VALUES ('proj',0,0,'Open'),('proj',0,1,'Done'),('proj',1,0,'Other')",
	} {
		if _, e := d0.ExecContext(ctx, q); e != nil {
			t.Fatal(e)
		}
	}
	const n = 6
	parallel := func(fn func(Store, string, int) error) {
		t.Helper()
		gate := make(chan struct{})
		out := make(chan error, 2)
		for i, s := range []Store{a, b} {
			go func(i int, s Store) { <-gate; out <- fn(s, []string{"alice", "bob"}[i], i) }(i, s)
		}
		close(gate)
		for range 2 {
			select {
			case e := <-out:
				if e != nil {
					t.Errorf("worker failed: %v", e)
				}
			case <-ctx.Done():
				t.Fatal("workers timed out")
			}
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	parallel(func(s Store, who string, worker int) error {
		for j := range n {
			_, e := s.Create(ctx, who, "proj", 0, fmt.Sprintf("task-%d-%d", worker, j), 0)
			if e != nil {
				return e
			}
		}
		return nil
	})
	read := func(column int) ([]int, map[int]string) {
		t.Helper()
		rows, e := d0.QueryContext(ctx, "SELECT task_id,position,title FROM pgcore_tasks WHERE project_id='proj' AND board_id=0 AND column_id=$1 ORDER BY position", column)
		if e != nil {
			t.Fatal(e)
		}
		defer rows.Close()
		ids := []int{}
		titles := map[int]string{}
		prev := -1
		for rows.Next() {
			var id, pos int
			var title string
			if e := rows.Scan(&id, &pos, &title); e != nil {
				t.Fatal(e)
			}
			if _, dup := titles[id]; dup || pos < 1 || (len(ids) > 0 && pos <= prev) {
				t.Fatalf("invalid order or duplicate id: pos=%d", pos)
			}
			prev = pos
			ids = append(ids, id)
			titles[id] = title
		}
		if e := rows.Err(); e != nil {
			t.Fatal(e)
		}
		return ids, titles
	}
	ids, titles := read(0)
	if len(ids) != 2*n {
		t.Fatalf("lost creates: %d", len(ids))
	}
	// Move half the cards concurrently, leaving others behind to exercise source
	// relative order as well as destination append. Inter-session ordering is unspecified.
	parallel(func(s Store, who string, w int) error {
		for i := 2 * w; i < len(ids); i += 4 {
			if _, e := s.Move(ctx, who, "proj", 0, ids[i], 1); e != nil {
				return e
			}
		}
		return nil
	})
	left, lm := read(0)
	right, rm := read(1)
	var wantLeft []int
	for i, id := range ids {
		if i%2 == 1 {
			wantLeft = append(wantLeft, id)
		} else if rm[id] != titles[id] {
			t.Fatal("moved ID/title not preserved")
		}
	}
	if !slices.Equal(left, wantLeft) || len(right) != n {
		t.Fatal("source order or destination membership changed")
	}
	for id, title := range lm {
		if titles[id] != title {
			t.Fatal("remaining ID/title changed")
		}
	}
	list, err := b.List(ctx, "bob", "proj", 0)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[int]int{}
	for _, col := range [][]int{left, right} {
		for index, id := range col {
			expected[id] = index + 1
		}
	}
	for _, task := range list {
		if expected[task.ID] != task.Position {
			t.Fatalf("visible position %d, want %d", task.Position, expected[task.ID])
		}
	}
	unchanged, err := b.Move(ctx, "bob", "proj", 0, left[0], 0)
	if err != nil || unchanged.Position != 1 {
		t.Fatal("no-op returned a sparse storage position")
	}
	if _, e := a.Move(ctx, "alice", "proj", 0, right[0], 1); e != nil {
		t.Fatal(e)
	}
	same, _ := read(1)
	if !slices.Equal(right, same) {
		t.Fatal("no-op move reordered column")
	}
	if _, e := a.Create(ctx, "alice", "proj", 1, "independent", 0); e != nil {
		t.Fatal(e)
	}
	for _, s := range []Store{a, b} {
		if list, e := s.List(ctx, "bob", "proj", 0); e != nil || len(list) != 2*n {
			t.Fatal("board state differs across instances")
		}
		if list, e := s.List(ctx, "bob", "proj", 1); e != nil || len(list) != 1 {
			t.Fatal("boards not isolated")
		}
	}
	if _, e := d0.ExecContext(ctx, "UPDATE pgcore_members SET role='viewer' WHERE project_id='proj' AND user_id='bob'"); e != nil {
		t.Fatal(e)
	}
	if _, e := b.Create(ctx, "bob", "proj", 0, "denied", 0); !errors.Is(e, ErrForbidden) {
		t.Fatal("downgraded member can create")
	}
	if _, e := d0.ExecContext(ctx, "DELETE FROM pgcore_members WHERE project_id='proj' AND user_id='bob'"); e != nil {
		t.Fatal(e)
	}
	deny := func(e error) {
		t.Helper()
		if !errors.Is(e, ErrForbidden) && !errors.Is(e, ErrNotFound) {
			t.Fatal("revoked member did not receive access denial")
		}
	}
	_, e := b.List(ctx, "bob", "proj", 0)
	deny(e)
	_, e = b.Move(ctx, "bob", "proj", 0, right[0], 0)
	deny(e)
	same, _ = read(1)
	if !slices.Equal(same, right) {
		t.Fatal("denied move changed order")
	}
}
