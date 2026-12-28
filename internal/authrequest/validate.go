// Package authrequest validates the registered-client part of AUT-20.
// It does not resolve remote client metadata, create sessions or authenticate users.
package authrequest

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"kanban/internal/authclients"
)

type Registry interface {
	FindActive(context.Context, string) (*authclients.Client, error)
}
type Request struct {
	ClientID, RedirectURI, State, ResponseType, Challenge, ChallengeMethod, Resource, Provider string
	Scopes                                                                                     []string
}

// Failure describes the intended response. Location is empty for all local failures.
type Failure struct {
	Status         int
	Code, Location string
}

func (f *Failure) Error() string { return f.Code }

// Validate accepts the raw URL query so malformed parameters are never silently dropped.
// issuer must be the trusted service origin, not derived from an untrusted Host header.
func Validate(ctx context.Context, raw, issuer string, reg Registry) (Request, *Failure) {
	bad := func(code string) (Request, *Failure) { return Request{}, &Failure{Status: 400, Code: code} }
	q, e := url.ParseQuery(raw)
	if e != nil {
		return bad("invalid_request")
	}
	one := func(k string) string {
		v := q[k]
		if len(v) != 1 {
			return ""
		}
		return v[0]
	}
	id := one("client_id")
	if id == "" {
		return bad("invalid_request")
	}
	if reg == nil {
		return bad("client_not_found")
	}
	client, e := reg.FindActive(ctx, id)
	if e != nil || client == nil || !client.Active || client.ID != id || (client.Type != "public" && client.Type != "confidential") {
		return bad("client_not_found")
	}
	callback := one("redirect_uri")
	if callback == "" || !slices.Contains(client.RedirectURIs, callback) {
		return bad("invalid_request")
	}
	u, e := url.Parse(callback)
	if e != nil || !u.IsAbs() || u.Host == "" || u.User != nil || u.Fragment != "" {
		return bad("invalid_request")
	}
	state := one("state")
	if q.Has("state") && state == "" {
		return bad("invalid_request")
	}
	fail := func(code string) (Request, *Failure) {
		v := u.Query()
		v.Set("error", code)
		v.Del("state")
		if state != "" {
			v.Set("state", state)
		}
		u.RawQuery = v.Encode()
		return Request{}, &Failure{302, code, u.String()}
	}
	rt := one("response_type")
	if rt == "" {
		return fail("invalid_request")
	}
	if rt != "code" || !slices.Contains(client.ResponseTypes, "code") {
		return fail("unsupported_response_type")
	}
	if !slices.Contains(client.GrantTypes, "authorization_code") {
		return fail("unauthorized_client")
	}
	method, challenge := one("code_challenge_method"), one("code_challenge")
	if method != "S256" || challenge == "" {
		return fail("invalid_request")
	}
	resource := one("resource")
	if resource == "" || (resource != issuer && resource != issuer+"/mcp" && resource != "urn:core:internal") {
		return fail("invalid_target")
	}
	scope := one("scope")
	if !q.Has("scope") {
		scope = "core:read:write"
	} else if len(q["scope"]) != 1 {
		return fail("invalid_request")
	}
	var scopes []string
	for _, s := range strings.Split(scope, " ") {
		switch s {
		case "core:read:write", "mcp:read:write", "admin:read:write":
		default:
			return fail("invalid_scope")
		}
		if slices.Contains(client.AllowedScopes, s) && !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	if len(scopes) == 0 {
		return fail("invalid_scope")
	}
	provider := one("idp_hint")
	if !q.Has("idp_hint") {
		provider = "yandex"
	}
	if provider != "yandex" && provider != "github" {
		return fail("invalid_request")
	}
	return Request{ClientID: id, RedirectURI: callback, State: state, ResponseType: rt, Challenge: challenge, ChallengeMethod: method, Resource: resource, Provider: provider, Scopes: scopes}, nil
}
