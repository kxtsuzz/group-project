package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTunnelBoundary(t *testing.T) {
	h := tunnelHandler("https://team.example", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		path, host, proto string
		want              int
	}{
		{"/login", "team.example", "https", 204},
		{"/login", "team.example", "", 204},
		{"/projects/abc", "team.example", "https", 204},
		{"/join/test", "team.example", "https", 204},
		{"/oauth2/token", "team.example", "https", 404},
		{"/api/v1/admin/users", "team.example", "https", 404},
		{"/admin/clients", "team.example", "https", 404},
		{"/data/github.json", "team.example", "https", 404},
		{"/projects/../admin", "team.example", "https", 404},
		{"/login", "wrong.example", "https", 400},
		{"/login", "team.example", "http", 400},
	} {
		r := httptest.NewRequest("GET", "http://"+tc.host+tc.path, nil)
		r.Header.Set("X-Forwarded-Proto", tc.proto)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s: %d", tc.path, w.Code)
		}
	}
}
