package main

import (
	"kanban/internal/authgrant"
	"kanban/internal/authstate"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeviceRouteConfiguration(t *testing.T) {
	for _, tc := range []struct {
		store *authstate.DeviceStore
		want  string
	}{
		{nil, "unsupported_grant_type"},
		{&authstate.DeviceStore{}, "invalid_request"},
	} {
		mux := http.NewServeMux()
		registerTokenRoute(mux, "https://auth.example.test", nil, tc.store)
		// No client_id in the POST body. Query parameters must never fill it in.
		r := httptest.NewRequest("POST", "/oauth2/token?client_id=ignored", strings.NewReader("grant_type="+string(authgrant.Device)))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 400 || !strings.Contains(w.Body.String(), tc.want) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}
