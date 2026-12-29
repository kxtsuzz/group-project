package main

import (
	"errors"

	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// The tunnel terminates TLS. Only browser redirects cross the public relay.
// Token exchange, refresh, profile lookups and JWKS use a loopback connection.
type tunnelAuthTransport struct{ issuer string }

func (t tunnelAuthTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || "https://"+r.URL.Host != t.issuer || r.URL.User != nil {
		return nil, errors.New("unexpected auth origin")
	}
	local := r.Clone(r.Context())
	local.URL.Scheme = "http"
	local.URL.Host = "127.0.0.1:18783"
	return http.DefaultTransport.RoundTrip(local)
}

func tunnelHandler(issuer string, web http.Handler) http.Handler {
	auth := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:18783"})
	auth.Transport = &http.Transport{ResponseHeaderTimeout: 15 * time.Second}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if "https://"+r.Host != issuer || (r.Header.Get("X-Forwarded-Proto") != "" && r.Header.Get("X-Forwarded-Proto") != "https") {
			http.Error(w, "HTTPS required", 400)
			return
		}
		path := r.URL.Path
		if strings.Contains(path, "..") || strings.Contains(path, "//") || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		switch path {
		case "/oauth2/authorize", "/oauth2/login/github", "/oauth2/login/yandex", "/oauth2/callback/github", "/oauth2/callback/yandex":
			if r.Method != "GET" {
				http.NotFound(w, r)
				return
			}
			auth.ServeHTTP(w, r)
			return
		case "/", "/login", "/auth/login", "/board.css", "/login/callback", "/login/code/poll", "/login/device", "/login/device/confirm", "/logout", "/logout/all", "/home", "/settings", "/avatar.jpg", "/projects", "/api/v1/projects", "/api/v1/users/me":
		default:
			if !strings.HasPrefix(path, "/projects/") && !strings.HasPrefix(path, "/join/") && !strings.HasPrefix(path, "/api/v1/projects/") {
				http.NotFound(w, r)
				return
			}
		}
		if len(r.Header.Values("Authorization")) != 0 {
			http.Error(w, "browser session required", 401)
			return
		}
		web.ServeHTTP(w, r)
	})
}
