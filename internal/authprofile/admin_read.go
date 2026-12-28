package authprofile

import (
	"context"
	"net/http"
	"strings"
	"time"

	"kanban/internal/authusers"
)

type adminUserResponse struct {
	ID          string    `json:"user_id"`
	IDP         string    `json:"idp"`
	IDPUserID   string    `json:"idp_user_id"`
	DisplayName string    `json:"display_name"`
	SystemRole  string    `json:"system_role"`
	Active      bool      `json:"active"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func adminResponse(u authusers.User) adminUserResponse {
	return adminUserResponse{ID: u.ID, IDP: u.IDP, IDPUserID: u.IDPUserID, DisplayName: u.DisplayName, SystemRole: u.SystemRole, Active: u.Active, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt}
}

type adminUserSource interface {
	userSource
	List(context.Context) ([]authusers.User, error)
}

// NewAdminReadHandler never modifies users or refresh sessions.
func NewAdminReadHandler(issuer string, keys keySource, users adminUserSource) http.Handler {
	return withPolicy(http.MethodGet, issuer, keys, users, "admin:read:write", true, func(w http.ResponseWriter, r *http.Request, ctx context.Context, _ *authusers.User) {
		if r.URL.Path == "/admin/users" {
			all, err := users.List(ctx)
			if err != nil {
				failure(w, 500, "Внутренняя ошибка сервера", "")
				return
			}
			out := make([]adminUserResponse, len(all))
			for i, u := range all {
				out[i] = adminResponse(u)
			}
			reply(w, 200, out)
			return
		}
		id, ok := strings.CutPrefix(r.URL.Path, "/admin/users/")
		if !ok || id == "" || strings.Contains(id, "/") {
			failure(w, 404, notFound, "")
			return
		}
		u, err := users.ByID(ctx, id)
		if err != nil {
			failure(w, 500, "Внутренняя ошибка сервера", "")
			return
		}
		if u == nil {
			failure(w, 404, notFound, "")
			return
		}
		reply(w, 200, adminResponse(*u))
	})
}
