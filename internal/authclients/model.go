package authclients

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

var ErrInvalidRegistration = errors.New("invalid client registration")

type Registration struct {
	Name          string   `json:"client_name"`
	Type          string   `json:"client_type"`
	Description   *string  `json:"description"`
	RedirectURIs  []string `json:"redirect_uris"`
	GrantTypes    []string `json:"grant_types"`
	AllowedScopes []string `json:"allowed_scopes"`
}

type Client struct {
	ID                      string    `json:"client_id"`
	Name                    string    `json:"client_name"`
	Type                    string    `json:"client_type"`
	Description             *string   `json:"description"`
	RedirectURIs            []string  `json:"redirect_uris"`
	GrantTypes              []string  `json:"grant_types"`
	AllowedScopes           []string  `json:"allowed_scopes"`
	ResponseTypes           []string  `json:"response_types"`
	TokenEndpointAuthMethod string    `json:"token_endpoint_auth_method"`
	Active                  bool      `json:"active"`
	CreatedAt               time.Time `json:"created_at"`
	UpdatedAt               time.Time `json:"updated_at"`
}

func (r Registration) Validate() error {
	fail := func(s string) error { return fmt.Errorf("%w: %s", ErrInvalidRegistration, s) }
	if strings.TrimSpace(r.Name) == "" {
		return fail("client_name обязателен")
	}
	if r.Type != "confidential" && r.Type != "public" {
		return fail("client_type должен быть confidential или public")
	}
	check := func(name string, vs []string, valid func(string) bool) error {
		if len(vs) == 0 {
			return fail(name + " не может быть пустым")
		}
		seen := map[string]bool{}
		for _, v := range vs {
			if seen[v] {
				return fail(name + " содержит дубликаты")
			}
			seen[v] = true
			if !valid(v) {
				return fail(name + ": недопустимое значение")
			}
		}
		return nil
	}
	if err := check("redirect_uris", r.RedirectURIs, func(v string) bool {
		u, e := url.Parse(v)
		if e != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(v, "# \\ \t\n\r") {
			return false
		}
		return u.Scheme == "https" || (u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || u.Hostname() == "127.0.0.1"))
	}); err != nil {
		return err
	}
	if err := check("grant_types", r.GrantTypes, func(v string) bool {
		return slices.Contains([]string{"authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:device_code", "urn:ietf:params:oauth:grant-type:token-exchange"}, v)
	}); err != nil {
		return err
	}
	if slices.Contains(r.GrantTypes, "refresh_token") && !slices.Contains(r.GrantTypes, "authorization_code") {
		return fail("refresh_token требует authorization_code")
	}
	return check("allowed_scopes", r.AllowedScopes, func(v string) bool {
		return slices.Contains([]string{"core:read:write", "mcp:read:write", "admin:read:write"}, v)
	})
}
