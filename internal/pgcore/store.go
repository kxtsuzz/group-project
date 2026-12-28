package pgcore

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"strings"
	"unicode/utf8"
)

//go:embed schema.sql
var schema string
var (
	ErrNotFound  = errors.New("pgcore: not found")
	ErrForbidden = errors.New("pgcore: forbidden")
	ErrInvalid   = errors.New("pgcore: invalid input")
	errDB        = errors.New("pgcore: database unavailable")
)

type Store struct{ DB *sql.DB }
type Task struct {
	ID       int    `json:"id"`
	Column   int    `json:"column"`
	Position int    `json:"position"`
	Title    string `json:"title"`
}

func (s Store) Initialize(ctx context.Context) error {
	if s.DB == nil {
		return errDB
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(518692203)"); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, schema); e != nil {
		return e
	}
	return tx.Commit()
}

// Membership is read from PostgreSQL for each operation. Lock order is always member then board;
// a concurrent revocation serializes with the operation, not with a process-local cache.
func (s Store) run(ctx context.Context, sub, project string, board int, write bool, fn func(*sql.Tx) error) error {
	if s.DB == nil {
		return errDB
	}
	if sub == "" || project == "" || board < 0 {
		return ErrNotFound
	}
	tx, e := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var role string
	e = tx.QueryRowContext(ctx, "SELECT role FROM pgcore_members WHERE project_id=$1 AND user_id=$2 FOR SHARE", project, sub).Scan(&role)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if role != "owner" && role != "admin" && role != "editor" && role != "viewer" {
		return ErrNotFound
	}
	if write && role == "viewer" {
		return ErrForbidden
	}
	query := "SELECT board_id FROM pgcore_boards WHERE project_id=$1 AND board_id=$2 FOR SHARE"
	if write {
		query = "SELECT board_id FROM pgcore_boards WHERE project_id=$1 AND board_id=$2 FOR UPDATE"
	}
	var id int
	e = tx.QueryRowContext(ctx, query, project, board).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit()
}

const cols = "task_id,column_id,position,title"

func scan(r interface{ Scan(...any) error }) (Task, error) {
	var t Task
	e := r.Scan(&t.ID, &t.Column, &t.Position, &t.Title)
	if errors.Is(e, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return t, e
}
func (s Store) List(ctx context.Context, sub, project string, board int) ([]Task, error) {
	out := []Task{}
	e := s.run(ctx, sub, project, board, false, func(tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, "SELECT "+cols+" FROM pgcore_tasks WHERE project_id=$1 AND board_id=$2 ORDER BY column_id,position,task_id", project, board)
		if e != nil {
			return e
		}
		defer rows.Close()
		position := 0
		for rows.Next() {
			t, e := scan(rows)
			if e != nil {
				return e
			}
			if len(out) > 0 && out[len(out)-1].Column != t.Column {
				position = 0
			}
			position++
			t.Position = position
			out = append(out, t)
		}
		return rows.Err()
	})
	if e != nil {
		return nil, e
	}
	return out, nil
}

// Storage positions may have gaps after moves. Clients use one-based ranks.
func visiblePosition(ctx context.Context, tx *sql.Tx, project string, board int, t *Task) error {
	return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM pgcore_tasks WHERE project_id=$1 AND board_id=$2 AND column_id=$3 AND (position,task_id)<=($4,$5)", project, board, t.Column, t.Position, t.ID).Scan(&t.Position)
}
func checkColumn(ctx context.Context, tx *sql.Tx, project string, board, column int) error {
	var id int
	e := tx.QueryRowContext(ctx, "SELECT column_id FROM pgcore_columns WHERE project_id=$1 AND board_id=$2 AND column_id=$3 FOR KEY SHARE", project, board, column).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrInvalid
	}
	return e
}
func (s Store) Create(ctx context.Context, sub, project string, board int, title string, column int) (Task, error) {
	var out Task
	e := s.run(ctx, sub, project, board, true, func(tx *sql.Tx) error {
		title = strings.TrimSpace(title)
		if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > 120 || strings.ContainsRune(title, 0) {
			return ErrInvalid
		}
		if e := checkColumn(ctx, tx, project, board, column); e != nil {
			return e
		}
		var e error
		out, e = scan(tx.QueryRowContext(ctx, "INSERT INTO pgcore_tasks(project_id,board_id,column_id,title,task_id,position) SELECT $1,$2,$3,$4,COALESCE(MAX(task_id),0)+1,COALESCE(MAX(position) FILTER(WHERE column_id=$3),0)+1 FROM pgcore_tasks WHERE project_id=$1 AND board_id=$2 RETURNING "+cols, project, board, column, title))
		if e != nil {
			return e
		}
		return visiblePosition(ctx, tx, project, board, &out)
	})
	if e != nil {
		return Task{}, e
	}
	return out, nil
}
func (s Store) Move(ctx context.Context, sub, project string, board, task, column int) (Task, error) {
	var out Task
	e := s.run(ctx, sub, project, board, true, func(tx *sql.Tx) error {
		t, e := scan(tx.QueryRowContext(ctx, "SELECT "+cols+" FROM pgcore_tasks WHERE project_id=$1 AND board_id=$2 AND task_id=$3 FOR UPDATE", project, board, task))
		if e != nil {
			return e
		}
		if t.Column == column {
			out = t
			return visiblePosition(ctx, tx, project, board, &out)
		}
		if e = checkColumn(ctx, tx, project, board, column); e != nil {
			return e
		}
		out, e = scan(tx.QueryRowContext(ctx, "UPDATE pgcore_tasks SET column_id=$4,position=(SELECT COALESCE(MAX(position),0)+1 FROM pgcore_tasks WHERE project_id=$1 AND board_id=$2 AND column_id=$4) WHERE project_id=$1 AND board_id=$2 AND task_id=$3 RETURNING "+cols, project, board, task, column))
		if e != nil {
			return e
		}
		return visiblePosition(ctx, tx, project, board, &out)
	})
	if e != nil {
		return Task{}, e
	}
	return out, nil
}
