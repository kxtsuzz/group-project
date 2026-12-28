package authprofile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
)

type keySource interface {
	PublicKeys(context.Context) ([]authkeys.PublicKey, error)
}
type userSource interface {
	ByID(context.Context, string) (*authusers.User, error)
}

func reply(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
func failure(w http.ResponseWriter, status int, text, challenge string) {
	if challenge != "" {
		w.Header().Set("WWW-Authenticate", challenge)
	}
	reply(w, status, map[string]string{"error_description": text})
}

const notFound = "Пользователь не найден"
const invalid = `Bearer error="invalid_token"`

type authorizedAction func(http.ResponseWriter, *http.Request, context.Context, *authusers.User)

func withCaller(method, issuer string, keys keySource, users userSource, action authorizedAction) http.Handler {
	return withPolicy(method, issuer, keys, users, "core:read:write", false, action)
}
func withPolicy(method, issuer string, keys keySource, users userSource, scope string, requireAdmin bool, action authorizedAction) http.Handler {
	const authNeeded = "Требуется аутентификация"

	scopeChallenge := `Bearer error="insufficient_scope", scope="` + scope + `"`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != method {
			w.Header().Set("Allow", method)
			w.WriteHeader(405)
			return
		}
		vals := r.Header.Values("Authorization")
		if len(vals) != 1 {
			failure(w, 401, authNeeded, "Bearer")
			return
		}
		scheme, raw, ok := strings.Cut(vals[0], " ")
		if strings.EqualFold(vals[0], "Bearer") {
			failure(w, 401, authNeeded, invalid)
			return
		}
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(raw, " \t\r\n,") {
			failure(w, 401, authNeeded, "Bearer")
			return
		}
		if raw == "" {
			failure(w, 401, authNeeded, invalid)
			return
		}
		internal := func() { failure(w, 500, "Внутренняя ошибка сервера", "") }
		if issuer == "" || keys == nil || users == nil {
			internal()
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		public, err := keys.PublicKeys(ctx)
		if err != nil {
			internal()
			return
		}
		claims, err := authsessions.VerifyAccess(raw, issuer, issuer, time.Now(), public)
		if errors.Is(err, authsessions.ErrWrongAudience) {
			failure(w, 403, "Недостаточно прав", scopeChallenge)
			return
		}
		if err != nil || claims.Subject == "" {
			failure(w, 401, authNeeded, invalid)
			return
		}
		if !slices.Contains(strings.Fields(claims.Scope), scope) {
			failure(w, 403, "Недостаточно прав", scopeChallenge)
			return
		}
		caller, err := users.ByID(ctx, claims.Subject)
		if err != nil {
			internal()
			return
		}
		if caller == nil {
			failure(w, 401, notFound, invalid)
			return
		}
		if !caller.Active {
			failure(w, 403, "Пользователь заблокирован", "")
			return
		}
		if requireAdmin && !caller.CanAdminister() {
			failure(w, 403, "Недостаточно прав", "")
			return
		}
		action(w, r, ctx, caller)
	})
}

func NewHandler(issuer string, keys keySource, users userSource) http.Handler {
	return withCaller(http.MethodGet, issuer, keys, users, func(w http.ResponseWriter, r *http.Request, ctx context.Context, caller *authusers.User) {
		internal := func() { failure(w, 500, "Внутренняя ошибка сервера", "") }
		if r.URL.Path == "/users/me" {
			reply(w, 200, map[string]any{"user_id": caller.ID, "idp": caller.IDP, "display_name": caller.DisplayName, "system_role": caller.SystemRole, "created_at": caller.CreatedAt})
			return
		}
		id, ok := strings.CutPrefix(r.URL.Path, "/users/")
		if !ok || id == "" || strings.Contains(id, "/") {
			failure(w, 404, notFound, "")
			return
		}
		target, err := users.ByID(ctx, id)
		if err != nil {
			internal()
			return
		}
		if target == nil {
			failure(w, 404, notFound, "")
			return
		}
		name := target.DisplayName
		if !target.Active {
			name += " (заблокирован)"
		}
		reply(w, 200, map[string]string{"user_id": target.ID, "display_name": name})
	})
}

type sessionRevoker interface {
	RevokeAll(context.Context, string) (int64, error)
}

// NewLogoutHandler invalidates only the authenticated caller's refresh sessions.
func NewLogoutHandler(issuer string, keys keySource, users userSource, sessions sessionRevoker) http.Handler {
	return withCaller(http.MethodPost, issuer, keys, users, func(w http.ResponseWriter, r *http.Request, ctx context.Context, caller *authusers.User) {
		if r.URL.Path != "/users/me/logout" {
			http.NotFound(w, r)
			return
		}
		if sessions == nil {
			failure(w, 500, "Внутренняя ошибка сервера", "")
			return
		}
		count, err := sessions.RevokeAll(ctx, caller.ID)
		switch {
		case errors.Is(err, authsessions.ErrUserNotFound):
			failure(w, 401, notFound, invalid)
		case errors.Is(err, authsessions.ErrAccessDenied):
			failure(w, 403, "Пользователь заблокирован", "")
		case err != nil:
			failure(w, 500, "Внутренняя ошибка сервера", "")
		default:
			reply(w, 200, map[string]int64{"deleted_sessions": count})
		}
	})
}
