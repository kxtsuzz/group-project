package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	owner    = "Владелец"
	admin    = "Администратор"
	editor   = "Участник"
	viewer   = "Наблюдатель"
	teamFile = "data/teams.json"
)

type member struct{ Name, Role string }
type invitation struct {
	Role, Issuer string
	Expires      time.Time
}
type team struct {
	Name    string
	Members map[string]member
	Links   map[string]invitation
}
type access struct {
	Role         string
	Manage, Edit bool
}

func permissions(role string) access {
	manage := role == owner || role == admin
	return access{role, manage, manage || role == editor}
}
func canAssign(actor, role string) bool {
	return permissions(actor).Manage && (role == editor || role == viewer || (actor == owner && role == admin))
}
func (s *Workspace) user() string {
	if s.account == "" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(s.dir, "data/users/"), "/")
}
func (s *Workspace) key(i int) string {
	if s.account == "" {
		return strconv.Itoa(i)
	}
	return s.user() + "-" + strconv.Itoa(i)
}

// Caller holds a.mu. Resolve membership against the current session on every request.
func (a *auth) resolve(s *Workspace, key string) (*Workspace, int, team) {
	uid := s.user()
	t := a.teams[key]
	target := s
	raw := key
	if uid != "" {
		who, index, ok := strings.Cut(key, "-")
		if !ok {
			return nil, 0, team{}
		}
		raw = index
		if who != uid {
			if t.Members[uid].Role == "" || t.Members[who].Role != owner {
				return nil, 0, team{}
			}
			target = a.teamOwner(who, t)
			if target == nil {
				return nil, 0, team{}
			}
		}
	}
	i, err := strconv.Atoi(raw)
	if err != nil || i < 0 || i >= len(target.boards) || target.key(i) != key || target.boards[i].archived {
		return nil, 0, team{}
	}
	if t.Members == nil {
		t = team{target.boards[i].name, map[string]member{uid: {s.account, owner}}, map[string]invitation{}}
	}
	t.Name = target.boards[i].name
	return target, i, t
}

func (a *auth) projects(s *Workspace) map[string]string {
	result := map[string]string{}
	for i, b := range s.boards {
		if !b.archived {
			result[s.key(i)] = b.name
		}
	}
	for key, t := range a.teams {
		m := t.Members[s.user()]
		if m.Role != "" && m.Role != owner {
			x, i, _ := a.resolve(s, key)
			if x == nil {
				continue
			}
			result[key] = x.boards[i].name + " · " + s.ui().T("общий")
		}
	}
	return result
}

func loadTeams() map[string]team {
	teams, err := readTeams()
	if err != nil {
		panic(err)
	}
	return teams
}
func readTeams() (map[string]team, error) {
	teams := map[string]team{}
	raw, err := readDocument(teamFile)
	if os.IsNotExist(err) {
		return teams, nil
	}
	if err != nil || json.Unmarshal(raw, &teams) != nil || teams == nil {
		return nil, fmt.Errorf("Не удалось открыть список участников")
	}
	return teams, nil
}

// Copy before editing so a failed write cannot change permissions in memory.
func (t team) clone() team {
	t.Members = maps.Clone(t.Members)
	t.Links = maps.Clone(t.Links)
	return t
}
func (a *auth) persist(w http.ResponseWriter, key string, t team) bool {
	next := maps.Clone(a.teams)
	next[key] = t
	if save(teamFile, next) != nil {
		http.Error(w, "Не удалось сохранить доступ", 500)
		return false
	}
	a.teams = next
	return true
}
func digest(token string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(token))) }

var teamPage = templates("team.html", template.FuncMap{"canAssign": canAssign})
var joinPage = templates("join.html", nil)

func (a *auth) manage(w http.ResponseWriter, r *http.Request, s *Workspace, key string, t team) {
	uid := s.user()
	actor := t.Members[uid].Role
	deny := func() { uiError(w, r, "Недостаточно прав", 403) }
	if uid == "" {
		deny()
		return
	}
	link := ""
	if r.Method == "POST" {
		if !permissions(actor).Manage {
			deny()
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.ParseForm() != nil {
			uiError(w, r, "Ошибка формы", 400)
			return
		}
		t = t.clone()
		role := r.PostForm.Get("role")
		id := r.PostForm.Get("target")
		switch r.PostForm.Get("action") {
		case "invite":
			if !canAssign(actor, role) {
				deny()
				return
			}
			token := randomID()
			t.Links[digest(token)] = invitation{role, uid, time.Now().Add(24 * time.Hour)}
			link = baseURL + "/join/" + token
		case "revoke":
			if !canAssign(actor, t.Links[id].Role) {
				deny()
				return
			}
			delete(t.Links, id)
		case "role", "remove":
			m := t.Members[id]
			if !canAssign(actor, m.Role) {
				deny()
				return
			}
			if r.PostForm.Get("action") == "remove" {
				delete(t.Members, id)
			} else {
				if !canAssign(actor, role) {
					deny()
					return
				}
				m.Role = role
				t.Members[id] = m
			}
			if !permissions(t.Members[id].Role).Manage {
				for hash, v := range t.Links {
					if v.Issuer == id {
						delete(t.Links, hash)
					}
				}
			}
		default:
			uiError(w, r, "Неизвестное действие", 400)
			return
		}
		if !a.persist(w, key, t) {
			return
		}
		if link == "" {
			http.Redirect(w, r, r.URL.Path, 303)
			return
		}
	}
	active := map[string]invitation{}
	for hash, v := range t.Links {
		if time.Now().Before(v.Expires) && canAssign(actor, v.Role) {
			active[hash] = v
		}
	}
	teamPage.Execute(w, struct {
		Name, Key, Role, Link string
		Manage                bool
		Members               map[string]member
		Links                 map[string]invitation
		UI                    profileUI
	}{t.Name, key, actor, link, permissions(actor).Manage, t.Members, active, s.ui()})
}

func (a *auth) join(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	hash := digest(r.PathValue("token"))
	s := a.sessions[readCookie(r, "session_id")].space
	for key, t := range a.teams {
		v, ok := t.Links[hash]
		if !ok || !time.Now().Before(v.Expires) || !canAssign(t.Members[v.Issuer].Role, v.Role) {
			continue
		}
		who, _, ok := strings.Cut(key, "-")
		if !ok {
			continue
		}
		ws := a.teamOwner(who, t)
		if ws == nil {
			continue
		}
		x, i, _ := a.resolve(ws, key)
		if x != ws {
			continue
		}
		if s == nil {
			cookie(w, "join_pending", r.PathValue("token"), 600)
			http.Redirect(w, r, "/login", 303)
			return
		}
		cookie(w, "join_pending", "", -1)
		if t.Members[s.user()].Role != "" {
			http.Redirect(w, r, "/projects/"+key, 303)
			return
		}
		if r.Method == "POST" {
			t = t.clone()
			t.Members[s.user()] = member{s.account, v.Role}
			delete(t.Links, hash)
			if a.persist(w, key, t) {
				http.Redirect(w, r, "/projects/"+key, 303)
			}
			return
		}
		joinPage.Execute(w, struct {
			Name, Role, Account, Issuer string
			UI                          profileUI
		}{x.boards[i].name, v.Role, s.account, t.Members[v.Issuer].Name, s.ui()})
		return
	}
	uiError(w, r, "Ссылка использована, отменена или устарела. Попроси новое приглашение.", 410)
}
