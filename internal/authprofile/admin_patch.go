package authprofile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"kanban/internal/authusers"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"
)

type adminPatchSource interface {
	userSource
	PatchByAdmin(context.Context, string, string, authusers.AdminPatch) (*authusers.User, error)
}

func parseAdminPatch(raw []byte) (p authusers.AdminPatch, msg string) {
	const bad = "Некорректный JSON"
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return p, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return p, bad
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return p, bad
		}
		key, ok := t.(string)
		if !ok {
			return p, bad
		}
		if _, dup := fields[key]; dup {
			return p, bad
		}
		switch key {
		case "active", "system_role", "display_name":
		default:
			return p, "Поле " + key + " не поддерживается"
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return p, bad
		}
		fields[key] = v
	}
	if len(fields) == 0 {
		return p, "Тело запроса не содержит полей для изменения"
	}
	if b, ok := fields["active"]; ok {
		if json.Unmarshal(b, &p.Active) != nil || p.Active == nil {
			return p, "active должен быть true или false"
		}
	}
	if b, ok := fields["system_role"]; ok {
		if json.Unmarshal(b, &p.SystemRole) != nil || p.SystemRole == nil || (*p.SystemRole != "user" && *p.SystemRole != "admin") {
			return p, "system_role должен быть user или admin"
		}
	}
	if b, ok := fields["display_name"]; ok {
		if json.Unmarshal(b, &p.DisplayName) != nil || p.DisplayName == nil {
			return p, "display_name должен быть строкового типа"
		}
	}
	return p, ""
}

func NewAdminPatchHandler(issuer string, keys keySource, users adminPatchSource) http.Handler {
	return withPolicy(http.MethodPatch, issuer, keys, users, "admin:read:write", true, func(w http.ResponseWriter, r *http.Request, ctx context.Context, caller *authusers.User) {
		internal := func() { failure(w, 500, "Внутренняя ошибка сервера", "") }
		ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || ct != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
			failure(w, 415, "Ожидается application/json", "")
			return
		}
		id, ok := strings.CutPrefix(r.URL.Path, "/admin/users/")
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
		const self = "Нельзя изменять собственную учётную запись"
		if id == caller.ID {
			failure(w, 403, self, "")
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
		if err != nil {
			failure(w, 400, "Некорректный JSON", "")
			return
		}
		patch, msg := parseAdminPatch(raw)
		if msg != "" {
			failure(w, 400, msg, "")
			return
		}
		updated, err := users.PatchByAdmin(ctx, caller.ID, id, patch)
		switch {
		case errors.Is(err, authusers.ErrActorNotFound):
			failure(w, 401, notFound, invalid)
		case errors.Is(err, authusers.ErrBlocked):
			failure(w, 403, "Пользователь заблокирован", "")
		case errors.Is(err, authusers.ErrRoleDenied):
			failure(w, 403, "Недостаточно прав", "")
		case errors.Is(err, authusers.ErrSelfForbidden):
			failure(w, 403, self, "")
		case errors.Is(err, authusers.ErrTargetNotFound):
			failure(w, 404, notFound, "")
		case errors.Is(err, authusers.ErrInvalidPatch):
			failure(w, 400, "Некорректный JSON", "")
		case err != nil || updated == nil:
			internal()
		default:
			reply(w, 200, adminResponse(*updated))
		}
	})
}
