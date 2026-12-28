package authstate

import (
	"context"
	"encoding/json"
	"errors"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type ConfirmStore interface {
	Confirm(context.Context, string, string, string) (Confirmation, error)
}
type ConfirmKeys interface {
	PublicKeys(context.Context) ([]authkeys.PublicKey, error)
}
type ConfirmUsers interface {
	ByID(context.Context, string) (*authusers.User, error)
}

func NewConfirmHandler(issuer string, keys ConfirmKeys, users ConfirmUsers, store ConfirmStore) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "application/json")
		fail := func(n int, v, h string) {
			if h != "" {
				w.Header().Set("WWW-Authenticate", h)
			}
			w.WriteHeader(n)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": v})
		}
		if r.Method != "GET" && r.Method != "POST" {
			w.Header().Set("Allow", "GET, POST")
			w.WriteHeader(405)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		var p url.Values
		action, actor := "", ""
		if r.Method == "POST" {
			if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || len(r.Header.Values("Content-Type")) != 1 {
				fail(400, "invalid_request", "")
				return
			}
			if !authsessions.ValidIssuer(issuer) || keys == nil || users == nil {
				fail(500, "server_error", "")
				return
			}
			vs := r.Header.Values("Authorization")
			if len(vs) != 1 {
				fail(401, "invalid_token", "Bearer")
				return
			}
			scheme, raw, ok := strings.Cut(vs[0], " ")
			const invalid = `Bearer error="invalid_token"`
			const scope = `Bearer error="insufficient_scope", scope="core:read:write"`
			if strings.EqualFold(vs[0], "Bearer") {
				fail(401, "invalid_token", invalid)
				return
			}
			if !ok || !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(raw, " \t\r\n,") {
				fail(401, "invalid_token", "Bearer")
				return
			}
			ks, e := keys.PublicKeys(ctx)
			if e != nil {
				fail(500, "server_error", "")
				return
			}
			c, e := authsessions.VerifyAccess(raw, issuer, issuer, time.Now(), ks)
			if errors.Is(e, authsessions.ErrWrongAudience) {
				fail(403, "insufficient_scope", scope)
				return
			}
			if e != nil {
				fail(401, "invalid_token", invalid)
				return
			}
			if !slices.Contains(strings.Fields(c.Scope), "core:read:write") {
				fail(403, "insufficient_scope", scope)
				return
			}
			u, e := users.ByID(ctx, c.Subject)
			if e != nil {
				fail(500, "server_error", "")
				return
			}
			if u == nil || u.ID != c.Subject {
				fail(401, "invalid_token", invalid)
				return
			}
			if !u.Active {
				fail(403, "insufficient_scope", "")
				return
			}
			actor = c.Subject
			r.Body = http.MaxBytesReader(w, r.Body, 8192)
			if r.ParseForm() != nil {
				fail(400, "invalid_request", "")
				return
			}
			p = r.PostForm
			if len(p["action"]) != 1 || (p.Get("action") != "approve" && p.Get("action") != "deny") {
				fail(400, "invalid_request", "")
				return
			}
			action = p.Get("action")
		} else {
			var e error
			p, e = url.ParseQuery(r.URL.RawQuery)
			if e != nil {
				fail(400, "invalid_request", "")
				return
			}
		}
		if len(p["user_code"]) != 1 || !validCode(p.Get("user_code")) {
			fail(400, "invalid_request", "")
			return
		}
		if store == nil {
			fail(500, "server_error", "")
			return
		}
		v, e := store.Confirm(ctx, p.Get("user_code"), action, actor)
		switch {
		case errors.Is(e, ErrUserCode):
			fail(400, "invalid_user_code", "")
		case errors.Is(e, ErrDeviceExpired):
			fail(400, "expired_token", "")
		case e != nil:
			fail(500, "server_error", "")
		default:
			_ = json.NewEncoder(w).Encode(v)
		}
	})
}
