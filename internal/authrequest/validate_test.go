package authrequest

import (
	"context"
	"kanban/internal/authclients"
	"net/url"
	"slices"
	"testing"
)

type fixture struct{ c *authclients.Client }

func (f fixture) FindActive(context.Context, string) (*authclients.Client, error) { return f.c, nil }
func TestRegisteredAuthorize(t *testing.T) {
	const issuer = "https://auth.example"
	const cb = "https://client.example/cb?fixed=x"
	fresh := func() (url.Values, *authclients.Client) {
		return url.Values{"client_id": {"fixture"}, "redirect_uri": {cb}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {"opaque"}, "resource": {issuer}}, &authclients.Client{ID: "fixture", Type: "public", Active: true, ResponseTypes: []string{"code"}, GrantTypes: []string{"authorization_code"}, RedirectURIs: []string{cb}, AllowedScopes: []string{"core:read:write", "admin:read:write"}}
	}
	for _, tc := range []struct {
		name, key string
		vals      []string
		status    int
		code      string
	}{
		{"missing client", "client_id", nil, 400, "invalid_request"}, {"duplicate client", "client_id", []string{"a", "a"}, 400, "invalid_request"}, {"wrong redirect", "redirect_uri", []string{cb + "/"}, 400, "invalid_request"}, {"duplicate redirect", "redirect_uri", []string{cb, cb}, 400, "invalid_request"}, {"empty state", "state", []string{""}, 400, "invalid_request"}, {"duplicate state", "state", []string{"1", "1"}, 400, "invalid_request"}, {"missing response", "response_type", nil, 302, "invalid_request"}, {"other response", "response_type", []string{"token"}, 302, "unsupported_response_type"}, {"missing challenge", "code_challenge", nil, 302, "invalid_request"}, {"wrong method", "code_challenge_method", []string{"plain"}, 302, "invalid_request"}, {"resource duplicate", "resource", []string{issuer, issuer}, 302, "invalid_target"}, {"unrecognized resource", "resource", []string{"other"}, 302, "invalid_target"}, {"unknown scope", "scope", []string{"unknown"}, 302, "invalid_scope"}, {"duplicate scope parameter", "scope", []string{"core:read:write", "admin:read:write"}, 302, "invalid_request"}, {"not granted", "scope", []string{"mcp:read:write"}, 302, "invalid_scope"}, {"bad provider", "idp_hint", []string{"other"}, 302, "invalid_request"}} {
		t.Run(tc.name, func(t *testing.T) {
			q, c := fresh()
			q.Set("state", "state +&=")
			if tc.vals == nil {
				q.Del(tc.key)
			} else {
				q[tc.key] = tc.vals
			}
			_, e := Validate(context.Background(), q.Encode(), issuer, fixture{c})
			if e == nil || e.Status != tc.status || e.Code != tc.code {
				t.Fatal("wrong failure")
			}
			if e.Status == 400 {
				if e.Location != "" {
					t.Fatal("local response redirected")
				}
				return
			}
			u, err := url.Parse(e.Location)
			if err != nil || u.Host != "client.example" || u.Path != "/cb" || u.Query().Get("state") != "state +&=" || u.Query().Get("error") != tc.code || u.Query().Get("fixed") != "x" {
				t.Fatal("wrong registered callback response")
			}
		})
	}
	q, c := fresh()
	r, e := Validate(context.Background(), q.Encode(), issuer, fixture{c})
	if e != nil || r.Provider != "yandex" || r.State != "" || !slices.Equal(r.Scopes, []string{"core:read:write"}) {
		t.Fatal("defaults")
	}
	q.Set("scope", "admin:read:write mcp:read:write core:read:write")
	q.Set("resource", issuer+"/mcp")
	q.Set("idp_hint", "github")
	r, e = Validate(context.Background(), q.Encode(), issuer, fixture{c})
	if e != nil || r.Provider != "github" || !slices.Equal(r.Scopes, []string{"admin:read:write", "core:read:write"}) {
		t.Fatal("intersection or provider")
	}
	for _, entry := range []struct {
		change func(*authclients.Client)
		code   string
	}{{func(c *authclients.Client) { c.Active = false }, "client_not_found"}, {func(c *authclients.Client) { c.Type = "cimd" }, "client_not_found"}, {func(c *authclients.Client) { c.GrantTypes = nil }, "unauthorized_client"}, {func(c *authclients.Client) { c.ResponseTypes = nil }, "unsupported_response_type"}} {
		q, c := fresh()
		entry.change(c)
		_, failure := Validate(context.Background(), q.Encode(), issuer, fixture{c})
		if failure == nil || failure.Code != entry.code {
			t.Fatal("wrong registry constraint")
		}
	}
}
