package resourceapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTaskRouteShapeBeforeBearer(t *testing.T) {
	h := NewTasks("", nil, nil, nil, nil)
	for _, tc := range []struct {
		method, path string
		status       int
	}{{"GET", "/api/v1/projects/not/a/route", 404}, {"GET", "/api/v1/projects/p/boards/0/tasks", 401}, {"GET", "/api/v1/projects/p/boards/0/tasks/01", 404}, {"PUT", "/api/v1/projects/p/boards/0/tasks", 405}, {"GET", "/api/v1/projects/p/boards/0/tasks/1/files", 404}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%s: %d", tc.path, w.Code)
		}
	}
}
func TestTaskInputDoesNotAcceptMetadata(t *testing.T) {
	for _, body := range []string{`{"title":"a","column":0,"author_id":"x"}`, `{"title":"a","column":0,"column":1}`, `{"title":null,"column":0}`, `{} {}`} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if _, err := parseTask(r, httptest.NewRecorder(), "create"); err == nil {
			t.Fatal("accepted invalid task body")
		}
	}
}
