package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLocalWebLogoutContract(t *testing.T) {
	for _, site := range []struct {
		url    string
		secure bool
	}{{"https://127.0.0.1:8787/logout", true}, {"http://127.0.0.1:8787/logout", false}, {"http://example.test/logout", true}} {
		shared := &Workspace{}
		a := auth{sessions: map[string]session{"current": {shared, time.Now().Add(time.Hour)}, "other": {shared, time.Now().Add(time.Hour)}}}
		for _, step := range []struct {
			method string
			cookie bool
			want   int
		}{{"GET", true, 405}, {"POST", true, 302}, {"POST", true, 302}, {"POST", false, 302}} {
			r := httptest.NewRequest(step.method, site.url, nil)
			r.Header.Set("X-Forwarded-Proto", "https")
			if step.cookie {
				r.AddCookie(&http.Cookie{Name: "session_id", Value: "current"})
			}
			w := httptest.NewRecorder()
			a.logout(w, r)
			if w.Code != step.want || w.Body.Len() != 0 {
				t.Fatalf("got status %d body length %d", w.Code, w.Body.Len())
			}
			if _, ok := a.sessions["other"]; !ok {
				t.Fatal("other session removed")
			}
			if step.method == "GET" {
				if _, ok := a.sessions["current"]; !ok || w.Header().Get("Allow") != "POST" || len(w.Result().Cookies()) != 0 {
					t.Fatal("GET changed state or lacked Allow")
				}
				continue
			}
			if _, ok := a.sessions["current"]; ok || w.Header().Get("Location") != "/login" {
				t.Fatal("session or redirect incorrect")
			}
			found := false
			for _, c := range w.Result().Cookies() {
				if c.Name == "session_id" {
					found = true
					if c.Value != "" || c.MaxAge >= 0 || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != site.secure {
						t.Fatal("wrong cookie invalidation attributes")
					}
				}
			}
			if !found {
				t.Fatal("missing cookie invalidation")
			}
		}
	}
}
