package main

import (
	"bytes"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authclients"
	"kanban/internal/authgrant"
	"kanban/internal/authkeys"
	"kanban/internal/authprofile"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
)

func testBrowserTokens(t *testing.T, db *sql.DB, a *auth, id, secret, user string) {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	rs := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer rs.Close()
	keys := authkeys.Store{DB: db}
	users := authusers.Store{DB: db}
	sessions := authsessions.Store{DB: db}
	signer := authsessions.JWTSigner{Issuer: srv.URL, Active: keys.Active}
	o := &webOAuth{db: rs, issuer: srv.URL, id: id, secret: secret, client: srv.Client()}
	mux.Handle("/oauth2/jwks", authkeys.NewJWKSHandler(keys))
	mux.Handle("/users/me", authprofile.NewHandler(srv.URL, keys, users))
	refresh := authgrant.NewRefreshHandler(authclients.Store{DB: db}, sessions, signer)
	exchange := authgrant.NewExchangeHandler(srv.URL, db)
	mux.HandleFunc("/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			t.Error(e)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		v, e := url.ParseQuery(string(raw))
		if e != nil {
			t.Error("form")
			return
		}
		if v.Get("grant_type") == "refresh_token" {
			refresh.ServeHTTP(w, r)
		} else {
			exchange.ServeHTTP(w, r)
		}
	})
	core := newResourceAPI(srv.URL, db, a)
	for _, resource := range []string{coreAudience, srv.URL} {
		_, pair, err := sessions.CreatePair(t.Context(), authsessions.Grant{ClientID: id, UserID: user, Resource: resource, Scopes: []string{"core:read:write"}}, signer)
		if err != nil {
			t.Fatal(err)
		}
		s := webSession{Pair: pair, UserID: user, Expires: time.Now().Unix() + 30}
		if resource == coreAudience {
			s.Resource = coreAudience
		}
		rec := httptest.NewRecorder()
		if !o.saveSession(rec, httptest.NewRequest("GET", "/", nil), s) {
			t.Fatal("session creation")
		}
		cookie := rec.Result().Cookies()[0]
		updated, err := o.session(t.Context(), cookie.Value)
		if err != nil || updated.Resource != resource || updated.RefreshToken == pair.RefreshToken {
			t.Fatal("web refresh failed", err)
		}
		for _, path := range []string{"/api/v1/projects", "/api/v1/users/me"} {
			r := httptest.NewRequest("GET", path, nil)
			r.AddCookie(cookie)
			w := httptest.NewRecorder()
			o.browserAPI(w, r, core)
			if w.Code != 200 || strings.Contains(w.Body.String(), updated.AccessToken) || strings.Contains(w.Body.String(), updated.RefreshToken) {
				t.Fatalf("browser API %s returned %d or exposed credentials", path, w.Code)
			}
		}
	}
}
