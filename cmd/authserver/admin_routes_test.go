package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAdminUserRouteDispatch(t *testing.T) {
	mux := http.NewServeMux()
	mark := func(label string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Handler", label)
			w.Header().Set("X-Test-ID", r.PathValue("id"))
			w.WriteHeader(204)
		}
	}
	registerAdminRoutes(mux, mark("read"), mark("patch"))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, tc := range []struct {
		method, path, handler, id, allow string
		status                           int
	}{
		{"GET", "/admin/users/fixture", "read", "fixture", "", 204},
		{"PATCH", "/admin/users/fixture", "patch", "fixture", "", 204},
		{"POST", "/admin/users/fixture", "", "", "GET, PATCH", 405},
		{"HEAD", "/admin/users/fixture", "", "", "GET, PATCH", 405},
		{"PATCH", "/admin/users", "read", "", "", 204},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req, e := http.NewRequest(tc.method, srv.URL+tc.path, nil)
			if e != nil {
				t.Fatal(e)
			}
			resp, e := srv.Client().Do(req)
			if e != nil {
				t.Fatal(e)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status || resp.Header.Get("X-Handler") != tc.handler || resp.Header.Get("X-Test-ID") != tc.id || resp.Header.Get("Allow") != tc.allow {
				t.Fatalf("unexpected response: %d %v", resp.StatusCode, resp.Header)
			}
		})
	}
}
