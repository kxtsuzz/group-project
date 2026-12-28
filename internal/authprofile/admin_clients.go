package authprofile

import (
	"context"
	"kanban/internal/authclients"
	"kanban/internal/authusers"
	"net/http"
	"strings"
)

type adminClientSource interface {
	List(context.Context) ([]authclients.Client, error)
	ByID(context.Context, string) (*authclients.Client, error)
}

// NewAdminClientReadHandler serves AUT-09 and AUT-10. The read model excludes all secret material.
func NewAdminClientReadHandler(issuer string, keys keySource, users userSource, clients adminClientSource) http.Handler {
	return withPolicy(http.MethodGet, issuer, keys, users, "admin:read:write", true, func(w http.ResponseWriter, r *http.Request, ctx context.Context, _ *authusers.User) {
		if clients == nil {
			failure(w, 500, "Внутренняя ошибка сервера", "")
			return
		}
		if r.URL.Path == "/admin/clients" {
			rows, e := clients.List(ctx)
			if e != nil {
				failure(w, 500, "Внутренняя ошибка сервера", "")
				return
			}
			if rows == nil {
				rows = []authclients.Client{}
			}
			reply(w, 200, rows)
			return
		}
		id, ok := strings.CutPrefix(r.URL.Path, "/admin/clients/")
		if !ok || id == "" || strings.Contains(id, "/") {
			failure(w, 404, "Клиент не найден", "")
			return
		}
		c, e := clients.ByID(ctx, id)
		if e != nil {
			failure(w, 500, "Внутренняя ошибка сервера", "")
			return
		}
		if c == nil {
			failure(w, 404, "Клиент не найден", "")
			return
		}
		reply(w, 200, *c)
	})
}
