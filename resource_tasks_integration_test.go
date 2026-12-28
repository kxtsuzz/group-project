package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"

	"strings"
	"testing"
)

func testResourceTaskLifecycle(t *testing.T, srv *httptest.Server, token string, me, shared, foreign *Workspace) {
	t.Helper()
	base := func(w *Workspace) string { return "/api/v1/projects/" + w.key(0) + "/boards/0/tasks" }
	call := func(method, path, body string, status int) map[string]any {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal("task request")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		r, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal("task API transport")
		}
		defer r.Body.Close()
		if r.StatusCode != status {
			t.Fatalf("%s task endpoint status=%d want=%d", method, r.StatusCode, status)
		}
		var m map[string]any
		if status < 300 && json.NewDecoder(r.Body).Decode(&m) != nil {
			t.Fatal("task JSON")
		}
		return m
	}
	webURL := "/projects/" + me.key(0) + "/tasks/1"
	web := func(label string) {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+webURL, nil)
		req.AddCookie(&http.Cookie{Name: "session_id", Value: "fixture-web"})
		res, e := srv.Client().Do(req)
		if e != nil {
			t.Fatal("Web transport")
		}
		defer res.Body.Close()
		b, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if e != nil || res.StatusCode != 200 || !strings.Contains(string(b), label) {
			t.Fatal("API task missing from its stable Web URL")
		}
	}
	own := base(me)
	call("POST", own, `{"title":"API-created card","column":0}`, 201)
	web("API-created card")
	call("PATCH", own+"/1", `{"title":"API-updated card","description":"Created through the resource API, edited and moved through HTTP."}`, 200)
	web("API-updated card")
	call("POST", own+"/1/move", `{"column":1}`, 200)
	web("API-updated card")
	m := call("GET", own+"/1", "", 200)
	if m["column"] != float64(1) || m["id"] != float64(1) {
		t.Fatal("move changed ID or failed to persist")
	}
	for _, other := range []*Workspace{shared, foreign} {
		status := 403
		if other == foreign {
			status = 404
		}
		call("POST", base(other), `{"title":"API-created card","column":0}`, status)
		call("PATCH", base(other)+"/1", `{"title":"API-updated card","description":"Created through the resource API, edited and moved through HTTP."}`, status)
		call("POST", base(other)+"/1/move", `{"column":1}`, status)
	}
}
