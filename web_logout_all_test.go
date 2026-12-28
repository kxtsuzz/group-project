package main

import (
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authsessions"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestLogoutAllDevices(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/users/me/logout" || r.Header.Get("Authorization") != "Bearer current" {
			t.Error("wrong logout request")
		}
		calls.Add(1)
		w.Write([]byte(`{"deleted_sessions":2}`))
	}))
	defer srv.Close()
	rs := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer rs.Close()
	o := &webOAuth{db: rs, issuer: srv.URL, client: srv.Client()}
	a := &auth{web: o}
	login := func(user string) *http.Cookie {
		w := httptest.NewRecorder()
		if !o.saveSession(w, httptest.NewRequest("GET", "/", nil), webSession{UserID: user, Expires: time.Now().Unix() + 300, Pair: authsessions.Pair{AccessToken: "current", RefreshToken: "refresh"}}) {
			t.Fatal("login")
		}
		return w.Result().Cookies()[0]
	}
	one, two, other := login("first"), login("first"), login("second")
	for _, method := range []string{"GET", "POST"} {
		r := httptest.NewRequest(method, "https://localhost/logout/all", nil)
		r.AddCookie(one)
		w := httptest.NewRecorder()
		a.logout(w, r)
		if method == "GET" && (w.Code != 405 || calls.Load() != 0) {
			t.Fatal("GET revoked sessions")
		}
		if method == "POST" && (w.Code != 302 || calls.Load() != 1) {
			t.Fatal("revocation failed")
		}
	}
	for _, c := range []*http.Cookie{one, two} {
		if _, e := o.session(t.Context(), c.Value); e != redis.Nil {
			t.Fatal("still signed in")
		}
	}
	for _, c := range []*http.Cookie{other, login("first")} {
		if _, e := o.session(t.Context(), c.Value); e != nil {
			t.Fatal(e)
		}
	}
}
