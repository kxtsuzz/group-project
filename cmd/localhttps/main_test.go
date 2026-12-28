package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalRoutes(t *testing.T) {
	handler := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
	}
	mux := routes(handler(201), handler(202))
	for _, tc := range []struct {
		path string
		want int
	}{{"/oauth2/callback/yandex", 202}, {"/oauth2/token", 202}, {"/admin/users", 202}, {"/api/v1/admin/users", 201}, {"/api/v1/users/me", 201}, {"/login/callback", 201}, {"/login", 201}, {"/.well-known/oauth-authorization-server", 202}} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "https://"+addr+tc.path, nil))
		if w.Code != tc.want {
			t.Fatal(tc.path)
		}
	}
	for _, p := range []string{"github", "yandex"} {
		path := "/oauth2/callback/" + p + "?state=123&code=abc"
		w := httptest.NewRecorder()
		redirect(w, httptest.NewRequest("GET", "http://"+legacy+path, nil))
		if w.Code != 302 || w.Header().Get("Location") != "https://"+addr+path {
			t.Fatal(p)
		}
	}
}
