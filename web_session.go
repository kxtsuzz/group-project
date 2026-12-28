package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authsessions"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var replaceWebSession = redis.NewScript(`
if redis.call("GET", KEYS[1]) ~= ARGV[1] then return 0 end
redis.call("SET",KEYS[1],ARGV[2],"KEEPTTL")
return 1`)
var unlockRefresh = redis.NewScript(`if redis.call("GET",KEYS[1])==ARGV[1] then return redis.call("DEL",KEYS[1]) end return 0`)

func (o *webOAuth) session(ctx context.Context, id string) (webSession, error) {
	key := "session:" + id
	var s webSession
	raw, e := o.db.Get(ctx, key).Result()
	if e != nil {
		return s, e
	}
	if json.Unmarshal([]byte(raw), &s) != nil || s.UserID == "" || s.RefreshToken == "" {
		return s, redis.Nil
	}
	generation, err := o.db.Get(ctx, "generation:"+s.UserID).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return s, err
	}
	if generation != s.Generation {
		return s, redis.Nil
	}
	if time.Now().Unix()+60 < s.Expires {
		return s, nil
	}
	lock, owner := "refresh:"+id, randomID()
	ok, e := o.db.SetNX(ctx, lock, owner, 20*time.Second).Result()
	if e != nil {
		return s, e
	}
	if !ok {
		// Another tab is rotating the same single-use refresh token.
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return s, ctx.Err()
			case <-ticker.C:
				current, err := o.db.Get(ctx, key).Result()
				if err != nil {
					return s, err
				}
				if current != raw {
					return readRotatedSession(current, s.UserID)
				}
				if o.db.Exists(ctx, lock).Val() == 0 {
					return o.session(ctx, id)
				}
			}
		}
	}
	defer unlockRefresh.Run(ctx, o.db, []string{lock}, owner)
	current, e := o.db.Get(ctx, key).Result()
	if e != nil {
		return s, e
	}
	if current != raw {
		return readRotatedSession(current, s.UserID)
	}
	resource := s.Resource
	if resource == "" {
		resource = o.issuer
	}
	next, e := o.tokens(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.RefreshToken}, "resource": {resource}, "client_id": {o.id}, "client_secret": {o.secret}})
	if errors.Is(e, authsessions.ErrInvalidGrant) {
		unlockRefresh.Run(ctx, o.db, []string{key}, raw)
		return s, redis.Nil
	}
	if e != nil {
		return s, e
	}
	if next.UserID != s.UserID {
		return s, redis.Nil
	}
	next.Created = s.Created
	next.Generation = s.Generation
	value, _ := json.Marshal(next)
	n, e := replaceWebSession.Run(ctx, o.db, []string{key}, raw, value).Int()
	if e != nil {
		return s, e
	}
	if n != 1 {
		return s, redis.Nil
	}
	return next, nil
}

func readRotatedSession(raw, subject string) (webSession, error) {
	var next webSession
	if json.Unmarshal([]byte(raw), &next) != nil || next.UserID != subject || next.Expires <= time.Now().Unix()+60 {
		return webSession{}, redis.Nil
	}
	return next, nil
}

func (a *auth) webRequest(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if path == "/login/code/poll" {
		return true
	}
	if strings.HasPrefix(path, "/api/") {
		if len(r.Header.Values("Authorization")) > 0 {
			return true
		}
		a.web.browserAPI(w, r, http.DefaultServeMux)
		return false
	}
	if strings.HasPrefix(path, "/pg/") || path == "/board.css" || path == "/login/callback" || path == "/logout" || path == "/logout/all" {
		return true
	}
	public := path == "/login" || path == "/auth/login" || strings.HasPrefix(path, "/join/")
	id := webID(r, "session_id")
	missing := func() bool {
		if id != "" {
			webCookie(w, "session_id", "", -1)
			a.mu.Lock()
			delete(a.sessions, id)
			a.mu.Unlock()
		}
		if public {
			return true
		}
		http.Redirect(w, r, "/login", 302)
		return false
	}
	if id == "" && len(r.CookiesNamed("session_id")) > 0 {
		webCookie(w, "session_id", "", -1)
		http.Redirect(w, r, "/login", 302)
		return false
	}
	if id == "" {
		return missing()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	s, e := a.web.session(ctx, id)
	if errors.Is(e, redis.Nil) {
		return missing()
	}
	if e != nil {
		w.WriteHeader(503)
		return false
	}
	u, e := a.web.user(ctx, s.UserID)
	if e != nil {
		w.WriteHeader(503)
		return false
	}
	if u == nil || !u.Active || u.ID != s.UserID || u.IDPUserID == "" || (u.IDP != "github" && u.IDP != "yandex") {
		return missing()
	}
	uid := legacyWorkspaceID(u.IDP, u.IDPUserID)
	a.mu.Lock()
	space := a.spaces[uid]
	if space == nil {
		space, e = loadWorkspace("data/users/"+uid+"/", u.DisplayName+" · "+u.IDP)
		if e == nil {
			a.spaces[uid] = space
		}
	}
	if e == nil {
		a.sessions[id] = session{space, time.Unix(s.Expires, 0)}
	}
	a.mu.Unlock()
	if e != nil {
		w.WriteHeader(500)
		return false
	}
	if path == "/home" {
		if token := readCookie(r, "join_pending"); len(token) == 43 && !strings.ContainsAny(token, "/?#\\") {
			webCookie(w, "join_pending", "", -1)
			http.Redirect(w, r, "/join/"+token, 302)
			return false
		}
	}
	return true
}
