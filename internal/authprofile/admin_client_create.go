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

type clientCreator interface {
	Create(context.Context, authclients.Registration) (authclients.Client, string, error)
}

func parseRegistration(raw []byte) (r authclients.Registration, msg string) {
	const bad = "Некорректный JSON"
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return r, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return r, bad
	}
	f := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return r, bad
		}
		name, ok := k.(string)
		if !ok {
			return r, bad
		}
		if _, dup := f[name]; dup {
			return r, bad
		}
		switch name {
		case "client_name", "client_type", "description", "grant_types", "redirect_uris", "allowed_scopes":
		default:
			return r, "Поле " + name + " не поддерживается"
		}
		var b json.RawMessage
		if d.Decode(&b) != nil {
			return r, bad
		}
		f[name] = b
	}
	if json.Unmarshal(f["client_type"], &r.Type) != nil || (r.Type != "confidential" && r.Type != "public") {
		return r, "client_type должен быть confidential или public"
	}
	if json.Unmarshal(f["client_name"], &r.Name) != nil || strings.TrimSpace(r.Name) == "" {
		return r, "client_name обязателен"
	}
	for _, v := range []struct {
		k string
		p *[]string
	}{{"redirect_uris", &r.RedirectURIs}, {"grant_types", &r.GrantTypes}, {"allowed_scopes", &r.AllowedScopes}} {
		if json.Unmarshal(f[v.k], v.p) != nil || *v.p == nil {
			return r, v.k + " обязателен и должен быть массивом"
		}
	}
	if b, ok := f["description"]; ok {
		if json.Unmarshal(b, &r.Description) != nil || r.Description == nil {
			return r, "description должен быть строкой"
		}
	}
	if err := r.Validate(); err != nil {
		m := strings.TrimPrefix(err.Error(), authclients.ErrInvalidRegistration.Error()+": ")
		switch m {
		case "grant_types: недопустимое значение":
			m = "grant_types содержит неподдерживаемый грант"
		case "allowed_scopes: недопустимое значение":
			m = "allowed_scopes содержит неизвестный scope"
		case "redirect_uris: недопустимое значение":
			m = "redirect_uris: разрешены https-URI и http-URI только для loopback-адресов"
		}
		return r, m
	}
	return r, ""
}

func NewAdminClientCreateHandler(issuer string, keys keySource, users userSource, clients clientCreator) http.Handler {
	return withPolicy(http.MethodPost, issuer, keys, users, "admin:read:write", true, func(w http.ResponseWriter, r *http.Request, ctx context.Context, _ *authusers.User) {
		if r.URL.Path != "/admin/clients" {
			failure(w, 404, "Клиент не найден", "")
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
			failure(w, 415, "Ожидается application/json", "")
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
		if err != nil {
			failure(w, 400, "Некорректный JSON", "")
			return
		}
		input, msg := parseRegistration(b)
		if msg != "" {
			failure(w, 400, msg, "")
			return
		}
		if clients == nil {
			failure(w, 500, "Внутренняя ошибка сервера", "")
			return
		}
		c, secret, err := clients.Create(ctx, input)
		if errors.Is(err, authclients.ErrInvalidRegistration) {
			failure(w, 400, "Некорректный JSON", "")
			return
		}
		if err != nil {
			failure(w, 500, "Внутренняя ошибка сервера", "")
			return
		}
		var value *string
		if c.Type == "confidential" {
			value = &secret
		}
		reply(w, 201, struct {
			authclients.Client
			Secret *string `json:"client_secret"`
		}{c, value})
	})
}
func AdminClientCollection(get, post http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			get.ServeHTTP(w, r)
		case "POST":
			post.ServeHTTP(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(405)
		}
	})
}
