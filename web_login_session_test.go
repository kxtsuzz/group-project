package main

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLoginSessionAndQuery(t *testing.T) {
	a := &auth{login: template.Must(template.ParseFiles("login.html")), sessions: map[string]session{
		"active":  {&Workspace{}, time.Now().Add(time.Hour)},
		"expired": {&Workspace{}, time.Now().Add(-time.Hour)},
	}}
	for _, tc := range []struct {
		path, id string
		status   int
		location string
	}{
		{"/login", "active", 302, "/home"},
		{"/login?type=github", "active", 302, "/home"},
		{"/login", "expired", 200, ""},
		{"/login", "missing", 200, ""},
		{"/home", "expired", 302, "/login"},
		{"/home", "", 302, "/login"},
		{"/login?type=github&type=yandex", "", 302, "/login"},
		{"/login?type=github&next=other", "", 302, "/login"},
		{"/login?type=other", "", 302, "/login"},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		if tc.id != "" {
			r.AddCookie(&http.Cookie{Name: "session_id", Value: tc.id})
		}
		w := httptest.NewRecorder()
		if tc.path == "/home" {
			a.home(w, r)
		} else {
			a.showLogin(w, r)
		}
		if w.Code != tc.status || w.Header().Get("Location") != tc.location {
			t.Errorf("%s %s: %d %q", tc.path, tc.id, w.Code, w.Header().Get("Location"))
		}
	}
}
