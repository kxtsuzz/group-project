// Package authgrant prepares the common registered-client branch of AUT-27.
// It exposes no HTTP endpoint, issues no tokens and does not resolve remote CIMD documents.
package authgrant

import (
	"context"
	"errors"
	"kanban/internal/authclients"
	"net/url"
	"slices"
)

type ClientSource interface {
	AuthenticateRegistered(context.Context, string, []string) (authclients.Client, error)
}
type Kind string

const (
	Code     Kind = "authorization_code"
	Refresh  Kind = "refresh_token"
	Device   Kind = "urn:ietf:params:oauth:grant-type:device_code"
	Exchange Kind = "urn:ietf:params:oauth:grant-type:token-exchange"
)

type Rejection string

func (e Rejection) Error() string { return string(e) }

const (
	InvalidRequest     Rejection = "invalid_request"
	InvalidClient      Rejection = "invalid_client"
	UnsupportedGrant   Rejection = "unsupported_grant_type"
	UnauthorizedClient Rejection = "unauthorized_client"
)

type Request struct {
	Kind   Kind
	Client authclients.Client
}

// Prepare takes only the parsed POST body (never merged query values).
// The enclosing endpoint must enforce POST, media type and a body size limit first.
func Prepare(ctx context.Context, p url.Values, clients ClientSource) (Request, error) {
	v := p["grant_type"]
	if len(v) != 1 || v[0] == "" {
		return Request{}, InvalidRequest
	}
	k := Kind(v[0])
	switch k {
	case Code, Refresh, Device, Exchange:
	default:
		return Request{}, UnsupportedGrant
	}
	ids := p["client_id"]
	if len(ids) != 1 || ids[0] == "" {
		return Request{}, InvalidRequest
	}
	if clients == nil {
		return Request{}, errors.New("authgrant: missing client store")
	}
	c, e := clients.AuthenticateRegistered(ctx, ids[0], p["client_secret"])
	switch {
	case errors.Is(e, authclients.ErrInvalidCredentials):
		return Request{}, InvalidClient
	case errors.Is(e, authclients.ErrUnexpectedSecret):
		return Request{}, InvalidRequest
	case e != nil:
		return Request{}, errors.New("authgrant: client store unavailable")
	}
	if !slices.Contains(c.GrantTypes, string(k)) {
		return Request{}, UnauthorizedClient
	}
	return Request{k, c}, nil
}
