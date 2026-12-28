package authprofile

import (
	"context"
	"errors"
	"io"
	"kanban/internal/authclients"
	"kanban/internal/authusers"
	"net/http"
	"strings"
	"time"
)

type secretRotator interface {
	RotateSecret(context.Context, string, string) (string, time.Time, error)
}

func NewClientRotateHandler(issuer string, keys keySource, users userSource, clients secretRotator) http.Handler {
	return withPolicy("POST", issuer, keys, users, "admin:read:write", true, func(w http.ResponseWriter, r *http.Request, ctx context.Context, actor *authusers.User) {
		if r.Body != nil {
			b, e := io.ReadAll(io.LimitReader(r.Body, 1))
			if e != nil || len(b) > 0 {
				failure(w, 415, "Тело запроса не поддерживается", "")
				return
			}
		}
		p, ok := strings.CutPrefix(r.URL.Path, "/admin/clients/")
		id, end := strings.CutSuffix(p, "/client-secret")
		if !ok || !end || id == "" || strings.Contains(id, "/") {
			failure(w, 404, "Клиент не найден", "")
			return
		}
		s, at, e := clients.RotateSecret(ctx, actor.ID, id)
		switch {
		case errors.Is(e, authclients.ErrActorGone):
			failure(w, 401, notFound, invalid)
		case errors.Is(e, authclients.ErrBlockedActor):
			failure(w, 403, "Пользователь заблокирован", "")
		case errors.Is(e, authclients.ErrRoleDenied):
			failure(w, 403, "Недостаточно прав", "")
		case errors.Is(e, authclients.ErrNoClient):
			failure(w, 404, "Клиент не найден", "")
		case errors.Is(e, authclients.ErrPublicClient):
			failure(w, 403, "У публичного клиента нет секрета - перегенерация не поддерживается", "")
		case e != nil:
			failure(w, 500, "Внутренняя ошибка сервера", "")
		default:
			reply(w, 200, map[string]any{"client_id": id, "client_secret": s, "client_secret_updated_at": at})
		}
	})
}
