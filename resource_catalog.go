package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	_ "github.com/lib/pq"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"kanban/internal/resourceapi"
	"net/http"
	"os"
	"sort"
)

func legacyWorkspaceID(provider, id string) string {
	sum := sha256.Sum256([]byte(provider + ":" + id))
	return hex.EncodeToString(sum[:])
}
func catalogBoard(b *Board, id int, name string) resourceapi.Board {
	out := resourceapi.Board{ID: id, Name: name, Columns: []resourceapi.Column{}}
	for _, i := range b.effectiveOrder() {
		out.Columns = append(out.Columns, resourceapi.Column{ID: i, Name: b.columns[i]})
	}
	return out
}

func (a *auth) resourceProjects(ctx context.Context, provider, id string) ([]resourceapi.Project, error) {
	uid := legacyWorkspaceID(provider, id)
	a.mu.Lock()
	defer a.mu.Unlock()
	s, e := a.resourceWorkspace(uid)
	if e != nil {
		return nil, e
	}
	out := make([]resourceapi.Project, 0)
	for key := range a.projects(s) {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		target, i, t := a.resolve(s, key)
		if target == nil {
			continue
		}
		role := t.Members[uid].Role
		switch role {
		case owner, admin, editor, viewer:
		default:
			continue
		}
		target.mu.Lock()
		b := target.boards[i]
		p := resourceapi.Project{ID: key, Name: b.name, Description: b.description, Role: role, Boards: []resourceapi.Board{catalogBoard(b, 0, primaryName)}}
		if permissions(role).Edit {
			p.People = map[string]string{}
			for memberID, m := range t.Members {
				if memberID != "" && permissions(m.Role).Edit && m.Name != "" {
					p.People[memberID] = m.Name
				}
			}
		}
		for j, v := range b.children {
			p.Boards = append(p.Boards, catalogBoard(v, j+1, v.name))
		}
		if resourceapi.IncludeAssignments(ctx) && permissions(role).Edit {
			p.Boards[0].Assignments = b.assignmentsFor(uid)
			for j, child := range b.children {
				p.Boards[j+1].Assignments = child.assignmentsFor(uid)
			}
		}
		target.mu.Unlock()
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func newResourceCatalog(issuer string, db *sql.DB, a *auth) http.Handler {
	return resourceapi.NewCatalog(issuer, authkeys.Store{DB: db}, authusers.Store{DB: db}, a.resourceProjects)
}

// Disabled unless both operator-supplied values are present. Never initializes the authorization DB.
func registerResourceCatalog(mux *http.ServeMux, a *auth) (*sql.DB, error) {
	issuer, i := os.LookupEnv("TASKCLOUD_RESOURCE_ISSUER")
	dsn, d := os.LookupEnv("TASKCLOUD_RESOURCE_AUTH_DSN")
	if !i && !d {
		return nil, nil
	}
	if !i || !d || dsn == "" || !authsessions.ValidIssuer(issuer) {
		return nil, errors.New("invalid resource API configuration")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, errors.New("invalid resource API database configuration")
	}
	handler := newResourceAPI(issuer, db, a)
	mux.Handle("/api/v1/projects", handler)
	mux.Handle("/api/v1/projects/", handler)
	return db, nil
}

func (a *auth) resourceWorkspace(uid string) (*Workspace, error) {
	s := a.spaces[uid]
	if s == nil {
		dir := "data/users/" + uid + "/"
		if work != nil {
			return readWorkspace(dir, uid)
		}
		info, e := os.Stat(dir)
		if os.IsNotExist(e) {
			s = &Workspace{dir: dir, account: uid}
		} else {
			if e != nil {
				return nil, e
			}
			if !info.IsDir() {
				return nil, errors.New("invalid workspace")
			}
			s, e = readWorkspace(dir, uid)
			if e != nil {
				return nil, e
			}
		}
		// Do not cache this synthetic display name as a Web profile.
	}
	return s, nil
}
