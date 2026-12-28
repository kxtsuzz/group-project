package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

var webAPIPaths = []struct {
	pattern *regexp.Regexp
	allow   string
	core    bool
}{
	{regexp.MustCompile("^/projects$"), "GET", true},
	{regexp.MustCompile("^/projects/[a-zA-Z0-9_-]+/boards/(0|[1-9][0-9]*)/tasks$"), "GET, POST", true},
	{regexp.MustCompile("^/projects/[a-zA-Z0-9_-]+/boards/(0|[1-9][0-9]*)/tasks/[1-9][0-9]*$"), "GET, PATCH", true},
	{regexp.MustCompile("^/projects/[a-zA-Z0-9_-]+/boards/(0|[1-9][0-9]*)/tasks/[1-9][0-9]*/move$"), "POST", true},
	{regexp.MustCompile("^/users/[a-zA-Z0-9_-]+$"), "GET", false},
	{regexp.MustCompile("^/users/me/logout$"), "POST", false},
	{regexp.MustCompile("^/admin/users$"), "GET", false},
	{regexp.MustCompile("^/admin/clients$"), "GET, POST", false},
	{regexp.MustCompile("^/admin/(users|clients)/[a-zA-Z0-9_-]+$"), "GET, PATCH", false},
	{regexp.MustCompile("^/admin/clients/[a-zA-Z0-9_-]+/client-secret$"), "POST", false},
}

func (o *webOAuth) browserAPI(w http.ResponseWriter, r *http.Request, core http.Handler) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, reason string) {
		w.WriteHeader(code)
		body := map[string]string{"error": reason}
		if reason == "session_expired" {
			body["message"] = "Не удалось получить или обновить токен доступа."
		}
		_ = json.NewEncoder(w).Encode(body)
	}
	path, ok := strings.CutPrefix(r.URL.EscapedPath(), "/api/v1")
	allow := ""
	useCore := false
	if ok {
		for _, route := range webAPIPaths {
			if route.pattern.MatchString(path) {
				allow = route.allow
				useCore = route.core
				break
			}
		}
	}
	if allow == "" {
		fail(404, "not_found")
		return
	}
	if !strings.Contains(", "+allow+", ", ", "+r.Method+", ") {
		w.Header().Set("Allow", allow)
		fail(405, "method_not_allowed")
		return
	}
	id := webID(r, "session_id")
	unauthorized := func() {
		if len(r.CookiesNamed("session_id")) > 0 {
			webCookie(w, "session_id", "", -1)
		}
		fail(401, "unauthorized")
	}
	if id == "" {
		unauthorized()
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	session, err := o.session(ctx, id)
	if errors.Is(err, redis.Nil) {
		unauthorized()
		return
	}
	if err != nil {
		fail(503, "service_unavailable")
		return
	}
	target := o.issuer
	if useCore {
		target = coreAudience
	}
	token, err := o.forAudience(ctx, id, session, target)
	if err != nil || token == "" {
		fail(401, "session_expired")
		return
	}
	headers := http.Header{}
	for _, name := range []string{"Content-Type", "Accept", "If-Match", "If-None-Match", "Idempotency-Key"} {
		for _, v := range r.Header.Values(name) {
			headers.Add(name, v)
		}
	}
	headers.Set("Authorization", "Bearer "+token)
	if useCore {
		// Embedded core already registers its resources under /api/v1.
		req := r.Clone(ctx)
		req.Header = headers
		core.ServeHTTP(noChallenge{w}, req)
		return
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, o.issuer+path, r.Body)
	if err != nil {
		fail(502, "bad_gateway")
		return
	}
	req.URL.RawQuery = r.URL.RawQuery
	req.ContentLength = r.ContentLength
	req.Header = headers
	resp, err := o.client.Do(req)
	if err != nil {
		fail(502, "bad_gateway")
		return
	}
	defer resp.Body.Close()
	for k, values := range resp.Header {
		switch strings.ToLower(k) {
		case "www-authenticate", "set-cookie", "connection", "transfer-encoding", "proxy-authenticate", "keep-alive", "upgrade", "authorization", "cache-control":
			continue
		}
		w.Header()[k] = values
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

type noChallenge struct{ http.ResponseWriter }

func (w noChallenge) WriteHeader(code int) {
	w.Header().Del("WWW-Authenticate")
	w.ResponseWriter.WriteHeader(code)
}
func (w noChallenge) Write(p []byte) (int, error) {
	w.Header().Del("WWW-Authenticate")
	return w.ResponseWriter.Write(p)
}
