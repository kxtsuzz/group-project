package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
	"kanban/internal/authclients"
	"kanban/internal/authrequest"
	"kanban/internal/authstate"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

type browserRegistry struct{ client authclients.Client }

func (reg browserRegistry) FindActive(context.Context, string) (*authclients.Client, error) {
	return &reg.client, nil
}

func TestBrowserLogin(t *testing.T) {
	const issuer = "https://auth.example.test"
	const callback = "https://app.example.test/callback"
	client := authclients.Client{ID: "test", Active: true, Type: "public", ResponseTypes: []string{"code"}, GrantTypes: []string{"authorization_code"}, AllowedScopes: []string{"core:read:write"}, RedirectURIs: []string{callback}}
	for _, name := range []string{"github", "yandex"} {
		t.Run(name, func(t *testing.T) {
			rs := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			defer rs.Close()
			store := authstate.CodeStore{Redis: rs}
			v := oauth2.GenerateVerifier()
			req := authrequest.Request{ClientID: client.ID, Provider: name, RedirectURI: callback, Resource: issuer, Challenge: oauth2.S256ChallengeFromVerifier(v)}
			code := browserLogin(t, http.NewServeMux(), browserRegistry{client}, store, issuer, req)
			a, e := store.Redeem(t.Context(), client.ID, code, callback, v, issuer)
			if e != nil || a.Identity.IDP != name || a.Identity.IDPUserID != "12345" || len(a.Request.Scopes) != 1 || a.Request.Scopes[0] != "core:read:write" {
				t.Fatal("wrong identity or permissions", e)
			}
		})
	}
}

func browserLogin(t *testing.T, mux *http.ServeMux, registry authrequest.Registry, store authstate.CodeStore, issuer string, req authrequest.Request) string {
	t.Helper()
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			if r.PostFormValue("code") != "provider-code" || r.PostFormValue("code_verifier") == "" {
				w.WriteHeader(400)
				return
			}
			fmt.Fprint(w, `{"access_token":"fixture","token_type":"Bearer"}`)
		case "/user":
			if r.Header.Get("Authorization") != "Bearer fixture" && r.Header.Get("Authorization") != "OAuth fixture" {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"id":12345,"login":"fixture","client_id":"test-app"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer idp.Close()
	p := provider{oauth2.Config{ClientID: "test-app", ClientSecret: "fixture", RedirectURL: issuer + "/oauth2/callback/" + req.Provider, Endpoint: oauth2.Endpoint{AuthURL: idp.URL + "/authorize", TokenURL: idp.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}}, idp.URL + "/user"}
	flow := browserFlow{issuer, registry, store, map[string]provider{req.Provider: p}}
	flow.register(mux)
	registerDiscovery(mux, issuer, true, true)
	get := func(path string, c *http.Cookie, status int) *http.Response {
		r := httptest.NewRequest("GET", path, nil)
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("path %s status %d want %d", r.URL.Path, w.Code, status)
		}
		return w.Result()
	}
	meta := get(discoveryPath, nil, 200)
	var doc map[string]any
	if meta.Header.Get("Content-Type") != "application/json" || json.NewDecoder(meta.Body).Decode(&doc) != nil || doc["authorization_endpoint"] != issuer+"/oauth2/authorize" {
		t.Fatal("metadata")
	}
	q := url.Values{"client_id": {req.ClientID}, "response_type": {"code"}, "resource": {req.Resource}, "redirect_uri": {req.RedirectURI}, "code_challenge": {req.Challenge}, "code_challenge_method": {"S256"}, "idp_hint": {req.Provider}, "state": {"client-state"}, "scope": {"core:read:write mcp:read:write"}}
	start := get("/oauth2/authorize?"+q.Encode(), nil, 302)
	cookie := start.Cookies()[0]
	login := start.Header.Get("Location")
	get(login, nil, 400)
	external, err := get(login, cookie, 302).Location()
	if err != nil || external.Query().Get("state") == "" || external.Query().Get("state") == "client-state" {
		t.Fatal("provider state")
	}
	callback := "/oauth2/callback/" + req.Provider + "?code=provider-code&state=" + url.QueryEscape(external.Query().Get("state"))
	get(callback, nil, 400)
	redirect, err := get(callback, cookie, 302).Location()
	if err != nil || redirect.Query().Get("state") != "client-state" || len(redirect.Query().Get("code")) != 43 {
		t.Fatal("callback")
	}
	get(callback, cookie, 400)
	return redirect.Query().Get("code")
}
