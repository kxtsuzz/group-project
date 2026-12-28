package resourceapi

import (
	"context"
	"encoding/json"
	"errors"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http"
	"slices"
	"strings"
	"time"
)

type Board struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}
type Project struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Role        string  `json:"role"`
	Boards      []Board `json:"boards"`
}
type Keys interface {
	PublicKeys(context.Context) ([]authkeys.PublicKey, error)
}
type Users interface {
	ByID(context.Context, string) (*authusers.User, error)
}
type Catalog func(context.Context, string, string) ([]Project, error)

func NewCatalog(issuer string, keys Keys, users Users, catalog Catalog) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		fail := func(status int, code, challenge string) {
			if challenge != "" {
				w.Header().Set("WWW-Authenticate", challenge)
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
		}
		if r.URL.Path != "/api/v1/projects" {
			fail(404, "not_found", "")
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			fail(405, "method_not_allowed", "")
			return
		}
		h := r.Header.Values("Authorization")
		if len(h) != 1 {
			fail(401, "invalid_token", "Bearer")
			return
		}
		scheme, raw, ok := strings.Cut(h[0], " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" || strings.ContainsAny(raw, " ,\t\r\n") {
			fail(401, "invalid_token", "Bearer")
			return
		}
		internal := func() { fail(500, "server_error", "") }
		if issuer == "" || keys == nil || users == nil || catalog == nil {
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
		cl, err := authsessions.VerifyAccess(raw, issuer, "urn:core:internal", time.Now(), public)
		if errors.Is(err, authsessions.ErrWrongAudience) {
			fail(401, "invalid_token", `Bearer error="invalid_token"`)
			return
		}
		if err != nil {
			fail(401, "invalid_token", `Bearer error="invalid_token"`)
			return
		}
		if !slices.Contains(strings.Fields(cl.Scope), "core:read:write") {
			fail(403, "insufficient_scope", `Bearer error="insufficient_scope", scope="core:read:write"`)
			return
		}
		u, err := users.ByID(ctx, cl.Subject)
		if err != nil {
			internal()
			return
		}
		if u == nil || u.ID != cl.Subject {
			fail(401, "invalid_token", `Bearer error="invalid_token"`)
			return
		}
		if !u.Active || (u.IDP != "github" && u.IDP != "yandex") || u.IDPUserID == "" {
			fail(403, "access_denied", "")
			return
		}
		list, err := catalog(ctx, u.IDP, u.IDPUserID)
		if err != nil {
			internal()
			return
		}
		if list == nil {
			list = []Project{}
		}
		_ = json.NewEncoder(w).Encode(struct {
			Projects []Project `json:"projects"`
		}{list})
	})
}
