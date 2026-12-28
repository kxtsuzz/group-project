package authprofile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"kanban/internal/authclients"
	"kanban/internal/authusers"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"
)

type adminClientPatcher interface {
	ByID(context.Context, string) (*authclients.Client, error)
	Patch(context.Context, string, string, func(*authclients.Client) error) (authclients.Client, error)
}

func fieldPatch(raw []byte) (func(*authclients.Client) error, string) {
	const bad = "Некорректный JSON"
	if !json.Valid(raw) || !utf8.Valid(raw) {
		return nil, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, _ := d.Token()
	if tok != json.Delim('{') {
		return nil, bad
	}
	f := map[string]json.RawMessage{}
	for d.More() {
		k, _ := d.Token()
		n := k.(string)
		if _, ok := f[n]; ok {
			return nil, bad
		}
		switch n {
		case "client_name", "description", "redirect_uris", "grant_types", "allowed_scopes", "active":
		default:
			return nil, "Поле " + n + " не поддерживается"
		}
		var b json.RawMessage
		if d.Decode(&b) != nil {
			return nil, bad
		}
		f[n] = b
	}
	if len(f) == 0 {
		return nil, "Тело запроса не содержит полей для изменения"
	}
	var active *bool
	if b, ok := f["active"]; ok {
		if json.Unmarshal(b, &active) != nil || active == nil {
			return nil, "active должен быть true или false"
		}
	}
	if b, ok := f["client_name"]; ok {
		var n string
		if json.Unmarshal(b, &n) != nil || strings.TrimSpace(n) == "" {
			return nil, "client_name должен быть непустой строкой"
		}
	}
	return func(c *authclients.Client) error {
		base := authclients.Registration{Name: c.Name, Type: c.Type, Description: c.Description, RedirectURIs: c.RedirectURIs, GrantTypes: c.GrantTypes, AllowedScopes: c.AllowedScopes}
		b, _ := json.Marshal(base)
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(b, &fields)
		for k, v := range f {
			if k != "active" {
				fields[k] = v
			}
		}
		if string(fields["description"]) == "null" {
			delete(fields, "description")
		}
		b, _ = json.Marshal(fields)
		r, msg := parseRegistration(b)
		if msg != "" {
			return invalidClientPatch(msg)
		}
		c.Name = r.Name
		c.Description = r.Description
		c.RedirectURIs = r.RedirectURIs
		c.AllowedScopes = r.AllowedScopes
		c.GrantTypes = r.GrantTypes
		if active != nil {
			c.Active = *active
		}
		return nil
	}, ""
}

type invalidClientPatch string

func (e invalidClientPatch) Error() string { return string(e) }
func NewClientPatchHandler(issuer string, keys keySource, users userSource, clients adminClientPatcher) http.Handler {
	return withPolicy("PATCH", issuer, keys, users, "admin:read:write", true, func(w http.ResponseWriter, r *http.Request, ctx context.Context, actor *authusers.User) {
		ct, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || ct != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
			failure(w, 415, "Ожидается application/json", "")
			return
		}
		id, ok := strings.CutPrefix(r.URL.Path, "/admin/clients/")
		if !ok || id == "" || strings.Contains(id, "/") {
			failure(w, 404, "Клиент не найден", "")
			return
		}
		target, e := clients.ByID(ctx, id)
		if e != nil {
			failure(w, 500, "Внутренняя ошибка сервера", "")
			return
		}
		if target == nil {
			failure(w, 404, "Клиент не найден", "")
			return
		}
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
		if e != nil {
			failure(w, 400, "Некорректный JSON", "")
			return
		}
		apply, msg := fieldPatch(b)
		if msg != "" {
			failure(w, 400, msg, "")
			return
		}
		c, e := clients.Patch(ctx, actor.ID, id, apply)
		var v invalidClientPatch
		switch {
		case errors.Is(e, authclients.ErrActorGone):
			failure(w, 401, notFound, invalid)
		case errors.Is(e, authclients.ErrBlockedActor):
			failure(w, 403, "Пользователь заблокирован", "")
		case errors.Is(e, authclients.ErrRoleDenied):
			failure(w, 403, "Недостаточно прав", "")
		case errors.As(e, &v):
			failure(w, 400, v.Error(), "")
		case errors.Is(e, authclients.ErrNoClient):
			failure(w, 404, "Клиент не найден", "")
		case e != nil:
			failure(w, 500, "Внутренняя ошибка сервера", "")
		default:
			reply(w, 200, c)
		}
	})
}
