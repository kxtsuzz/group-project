package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authsessions"
)

func TestWebAPI(t *testing.T) {
	rs := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer rs.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			http.Error(w, "denied", 400)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if r.Method != "PATCH" || r.URL.RequestURI() != "/admin/users/test?lang=ru" || string(b) != "{}" || r.Header.Get("Authorization") != "Bearer as-token" || r.Header.Get("Cookie") != "" {
			t.Error("wrong upstream request")
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.Header().Set("Set-Cookie", "private=1")
		w.Header().Set("X-Example", "ok")
		w.WriteHeader(403)
		w.Write([]byte(`{"error":"forbidden"}`))
	}))
	defer srv.Close()
	o := &webOAuth{db: rs, issuer: srv.URL, client: srv.Client()}
	a := &auth{web: o}
	now := time.Now().Unix()
	s := webSession{Resource: coreAudience, UserID: "qa", Expires: now + 300, AuthorizationToken: "as-token", AuthorizationExpiry: now + 180, Pair: authsessions.Pair{AccessToken: "core-token", RefreshToken: "refresh"}}
	login := func() *http.Cookie {
		w := httptest.NewRecorder()
		if !o.saveSession(w, httptest.NewRequest("GET", "/", nil), s) {
			t.Fatal("session")
		}
		return w.Result().Cookies()[0]
	}
	sid := login()
	old := http.DefaultServeMux
	defer func() { http.DefaultServeMux = old }()
	http.DefaultServeMux = http.NewServeMux()
	http.HandleFunc("/api/v1/projects", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "Bearer core-token" || r.URL.RawQuery != "assignments=mine" {
			t.Error("wrong core request")
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(200)
	})
	check := func(method, path string, c *http.Cookie, status int, reason string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://workspace.test/api/v1/"+path, strings.NewReader("{}"))
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		if a.webRequest(w, r) || w.Code != status || !strings.Contains(w.Body.String(), reason) || w.Header().Get("WWW-Authenticate") != "" || strings.Contains(w.Body.String(), "core-token") || strings.Contains(w.Body.String(), "as-token") {
			t.Fatalf("%s %s got %d", method, path, w.Code)
		}
		return w
	}
	check("GET", "users/me", nil, 401, "unauthorized")
	check("GET", "projects", nil, 401, "unauthorized")
	check("GET", "unknown", sid, 404, "not_found")
	check("GET", "users/%2e%2e", sid, 404, "not_found")
	if check("POST", "projects", sid, 405, "method_not_allowed").Header().Get("Allow") != "GET" {
		t.Fatal("Allow")
	}
	check("GET", "projects?assignments=mine", sid, 200, "")
	w := check("PATCH", "admin/users/test?lang=ru", sid, 403, "forbidden")
	if len(w.Result().Cookies()) != 0 || w.Header().Get("X-Example") != "ok" {
		t.Fatal("response headers")
	}
	s.AuthorizationExpiry = now + 20
	check("GET", "users/me", login(), 401, "session_expired")
	stale := &http.Cookie{Name: "session_id", Value: randomID()}
	cookies := check("GET", "users/me", stale, 401, "unauthorized").Result().Cookies()
	if len(cookies) != 1 || cookies[0].MaxAge >= 0 || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("stale cookie")
	}
	r := httptest.NewRequest("GET", "/api/v1/projects", nil)
	r.AddCookie(sid)
	r.Header.Set("Authorization", "Bearer external")
	if !a.webRequest(httptest.NewRecorder(), r) || r.Header.Get("Authorization") != "Bearer external" {
		t.Fatal("external credentials replaced")
	}
}
