package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
)

// The legacy handlers share a mutable object graph. Serialize its use locally;
// PostgreSQL serializes writers across instances and supplies snapshots to readers.
type workspaceStore struct {
	mu       sync.Mutex
	db       *sql.DB
	revision int64
	tx       *sql.Tx
	dirty    bool
}

var work *workspaceStore

func readDocument(key string) ([]byte, error) {
	if work == nil {
		return os.ReadFile(key)
	}
	var raw []byte
	err := work.tx.QueryRow("SELECT body FROM taskcloud_workspace_documents WHERE key=$1", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, os.ErrNotExist
	}
	return raw, err
}

func (s *workspaceStore) put(key string, raw []byte) error {
	if !workspaceKey.MatchString(key) {
		return errors.New("invalid workspace key")
	}
	s.dirty = true
	_, err := s.tx.Exec("INSERT INTO taskcloud_workspace_documents VALUES($1,$2::jsonb) ON CONFLICT(key) DO UPDATE SET body=excluded.body", key, string(raw))
	return err
}

func (s *workspaceStore) begin(ctx context.Context, write bool) (int64, error) {
	opts := &sql.TxOptions{}
	q := "SELECT revision FROM taskcloud_workspace_version WHERE singleton"
	if write {
		q += " FOR UPDATE"
	} else {
		opts.ReadOnly = true
		opts.Isolation = sql.LevelRepeatableRead
	}
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return 0, err
	}
	var v int64
	if err = tx.QueryRowContext(ctx, q).Scan(&v); err != nil {
		tx.Rollback()
		return 0, err
	}
	s.tx = tx
	s.dirty = false
	return v, nil
}

func (s *workspaceStore) serve(a *auth, w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func() { http.Error(w, "Хранилище проекта временно недоступно", 503) }
	write := r.Method != "GET" && r.Method != "HEAD"
	v, err := s.begin(r.Context(), write)
	if err != nil {
		fail()
		return
	}
	defer func() {
		s.tx.Rollback()
		s.tx = nil
		if s.dirty {
			s.revision = 0
		}
	}()
	if s.revision != v {
		local, e := readWorkspace("data/", "")
		if e != nil {
			fail()
			return
		}
		teams, e := readTeams()
		if e != nil {
			fail()
			return
		}
		// Redis is authoritative. webRequest restores the current session on demand.
		a.spaces = map[string]*Workspace{"local": local}
		a.sessions = map[string]session{}
		a.teams = teams
		s.revision = v
	}
	if !write {
		a.serve(w, r)
		return
	}
	// Do not acknowledge a change before PostgreSQL has committed all documents.
	buf := httptest.NewRecorder()
	a.serve(buf, r)
	if s.dirty && buf.Code < 400 {
		if _, err = s.tx.ExecContext(r.Context(), "UPDATE taskcloud_workspace_version SET revision=revision+1 WHERE singleton"); err != nil {
			fail()
			return
		}
		if err = s.tx.Commit(); err != nil {
			fail()
			return
		}
	}
	for k, values := range buf.Header() {
		w.Header()[k] = values
	}
	w.WriteHeader(buf.Code)
	_, _ = w.Write(buf.Body.Bytes())
}
