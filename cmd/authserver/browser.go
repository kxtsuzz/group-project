package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
	"kanban/internal/authrequest"
	"kanban/internal/authstate"
	"net/http"
	"net/url"
	"time"
)

type browserFlow struct {
	issuer    string
	registry  authrequest.Registry
	store     authstate.CodeStore
	providers map[string]provider
}
type pendingRequest struct {
	Request authrequest.Request
	Browser string
	Nonce   string
}
type providerRequest struct{ Key, Nonce, Verifier string }

const loginCookie = "__Host-taskcloud-login"

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (f browserFlow) register(mux *http.ServeMux) {
	for path, h := range map[string]http.HandlerFunc{"/oauth2/authorize": f.authorize, "/oauth2/login/{provider}": f.login, "/oauth2/callback/{provider}": f.callback} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			if r.Method != "GET" {
				w.Header().Set("Allow", "GET")
				w.WriteHeader(405)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			h(w, r.WithContext(ctx))
		})
	}
}

func (f browserFlow) authorize(w http.ResponseWriter, r *http.Request) {
	a, fail := authrequest.Validate(r.Context(), r.URL.RawQuery, f.issuer, f.registry)
	if fail != nil {
		if fail.Location != "" {
			http.Redirect(w, r, fail.Location, 302)
		} else {
			http.Error(w, fail.Code, fail.Status)
		}
		return
	}
	if _, ok := f.providers[a.Provider]; !ok {
		http.Error(w, "provider_unavailable", 503)
		return
	}
	cookie, e := r.Cookie(loginCookie)
	if e != nil || cookie.Value == "" {
		cookie = &http.Cookie{Name: loginCookie, Value: oauth2.GenerateVerifier()}
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Value: cookie.Value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 300})
	key := digest(a.ClientID + a.State)
	// Without a client state, isolate simultaneous sign-ins from different browsers.
	if a.State == "" {
		key = digest(a.ClientID + "\x00" + cookie.Value)
	}
	raw, _ := json.Marshal(pendingRequest{a, digest(cookie.Value), oauth2.GenerateVerifier()})
	db := f.store.Redis
	full := "oauth2_auth_request:" + key
	fresh, e := db.SetNX(r.Context(), full, raw, 5*time.Minute).Result()
	if e != nil {
		http.Error(w, "server_error", 500)
		return
	}
	if !fresh {
		old, _, ok := f.pending(r, key, a.Provider)
		if !ok || old.Request.ClientID != a.ClientID || old.Request.State != a.State {
			http.Error(w, "invalid_request", 400)
			return
		}
		if err := db.Expire(r.Context(), full, 5*time.Minute).Err(); err != nil {
			http.Error(w, "server_error", 500)
			return
		}
	}
	http.Redirect(w, r, "/oauth2/login/"+a.Provider+"?s="+key, 302)
}

func (f browserFlow) pending(r *http.Request, key, name string) (pendingRequest, string, bool) {
	var a pendingRequest
	cookie, e := r.Cookie(loginCookie)
	if e != nil || len(key) != 64 {
		return a, "", false
	}
	raw, e := f.store.Redis.Get(r.Context(), "oauth2_auth_request:"+key).Result()
	ok := e == nil && json.Unmarshal([]byte(raw), &a) == nil && a.Browser == digest(cookie.Value) && a.Request.Provider == name
	return a, raw, ok
}
func providerKey(name, id, state string) string {
	return "oauth2_" + name + "_id_request:" + digest(id+state)
}

func (f browserFlow) login(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	p, ok := f.providers[name]
	q, e := url.ParseQuery(r.URL.RawQuery)
	if !ok || e != nil || len(q["s"]) != 1 {
		http.Error(w, "invalid_request", 400)
		return
	}
	key := q.Get("s")
	a, _, valid := f.pending(r, key, name)
	if !valid {
		http.Error(w, "invalid_request", 400)
		return
	}
	state, v := oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	raw, _ := json.Marshal(providerRequest{key, a.Nonce, v})
	if !f.store.Redis.SetNX(r.Context(), providerKey(name, p.ClientID, state), raw, 5*time.Minute).Val() {
		http.Error(w, "server_error", 500)
		return
	}
	http.Redirect(w, r, p.AuthCodeURL(state, oauth2.S256ChallengeOption(v)), 302)
}

var takeRequest = redis.NewScript(`if redis.call("GET",KEYS[1])==ARGV[1] then return redis.call("DEL",KEYS[1]) end return 0`)

func (f browserFlow) callback(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	p, ok := f.providers[name]
	q, e := url.ParseQuery(r.URL.RawQuery)
	bad := func() { http.Error(w, "invalid_request", 400) }
	if !ok || e != nil || len(q["state"]) != 1 || q.Get("state") == "" || q.Has("code") == q.Has("error") || len(q["code"])+len(q["error"]) != 1 || q.Get("code")+q.Get("error") == "" {
		bad()
		return
	}
	ctx, db := r.Context(), f.store.Redis
	key := providerKey(name, p.ClientID, q.Get("state"))
	var attempt providerRequest
	raw, e := db.Get(ctx, key).Result()
	if e != nil || json.Unmarshal([]byte(raw), &attempt) != nil {
		bad()
		return
	}
	pending, original, valid := f.pending(r, attempt.Key, name)
	if !valid || pending.Nonce != attempt.Nonce {
		bad()
		return
	}
	take := func(k, v string) bool {
		n, err := takeRequest.Run(ctx, db, []string{k}, v).Int()
		return err == nil && n == 1
	}
	if !take(key, raw) {
		bad()
		return
	}
	a := pending.Request
	u, _ := url.Parse(a.RedirectURI)
	params := u.Query()
	for _, k := range []string{"state", "error", "code"} {
		params.Del(k)
	}
	if a.State != "" {
		params.Set("state", a.State)
	}
	if !take("oauth2_auth_request:"+attempt.Key, original) {
		bad()
		return
	}
	if q.Has("error") {
		params.Set("error", "access_denied")
	} else {
		id, err := p.identify(ctx, name, q.Get("code"), attempt.Verifier)
		if err != nil {
			http.Error(w, "provider_error", 502)
			return
		}
		code, err := f.store.Issue(ctx, authstate.Authorization{Request: a, Identity: id})
		if err != nil {
			http.Error(w, "server_error", 500)
			return
		}
		params.Set("code", code)
	}
	u.RawQuery = params.Encode()
	http.Redirect(w, r, u.String(), 302)
}
