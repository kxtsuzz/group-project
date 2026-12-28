package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnknownWebRouteContract(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/projects", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	mux.HandleFunc("GET /known/{id}", func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.PathValue("id"), 404) })
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveWebRoutes(mux, w, r) }))
	defer s.Close()
	for _, tc := range []struct {
		method, path, lang, content, body, allow string
		code                                     int
	}{{"GET", "/unknown", "ru", "text/html", "Страница не найдена", "", 404}, {"GET", "/unknown", "en", "text/html", "Page not found", "", 404}, {"HEAD", "/unknown", "ru", "text/html", "", "", 404}, {"GET", "/api/missing", "en", "application/json", `{"error":"not_found"}`, "", 404}, {"POST", "/api/v1/projects", "en", "text/plain", "", "GET", 405}, {"GET", "/api/v1/projects", "en", "", "", "", 401}, {"GET", "/known/preserved", "ru", "text/plain", "preserved", "", 404}} {
		req, _ := http.NewRequest(tc.method, s.URL+tc.path, nil)
		req.AddCookie(&http.Cookie{Name: "language", Value: tc.lang})
		resp, e := s.Client().Do(req)
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(resp.Body)
		resp.Body.Close()
		if e != nil {
			t.Fatal(e)
		}
		if resp.StatusCode != tc.code || !strings.HasPrefix(resp.Header.Get("Content-Type"), tc.content) || !strings.Contains(string(b), tc.body) || !strings.Contains(resp.Header.Get("Allow"), tc.allow) {
			t.Errorf("%s %s unexpected status %d or body/headers", tc.method, tc.path, resp.StatusCode)
		}
		if tc.content == "text/html" && tc.method == "GET" && (!strings.Contains(string(b), `href="/projects/catalog"`) || !strings.Contains(string(b), `href="/login"`)) {
			t.Fatal("navigation links missing")
		}
		if tc.method == "HEAD" && len(b) != 0 {
			t.Error("HEAD returned body")
		}
	}
}
