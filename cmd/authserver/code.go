package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"kanban/internal/authclients"
	"kanban/internal/authgrant"
	"kanban/internal/authsessions"
	"kanban/internal/authstate"
	"kanban/internal/authusers"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

func exchangeCode(w http.ResponseWriter, r *http.Request, p url.Values, db *sql.DB, store authstate.CodeStore, signer authsessions.JWTSigner) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	fail := func(err error) {
		status, key, reason := 500, "error", "server_error"
		var rejected authgrant.Rejection
		var invalid authstate.PollError
		switch {
		case errors.As(err, &rejected):
			status, reason = 400, rejected.Error()
		case errors.As(err, &invalid):
			status, reason = 400, invalid.Error()
		case errors.Is(err, authusers.ErrBlocked), errors.Is(err, authsessions.ErrAccessDenied):
			status, key, reason = 403, "error_description", "access_denied"
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{key: reason})
	}
	g, e := authgrant.Prepare(ctx, p, authclients.Store{DB: db})
	if e != nil {
		fail(e)
		return
	}
	one := func(k string) string {
		if len(p[k]) != 1 {
			return ""
		}
		return p[k][0]
	}
	a, e := store.Redeem(ctx, g.Client.ID, one("code"), one("redirect_uri"), one("code_verifier"), one("resource"))
	if e != nil {
		fail(e)
		return
	}
	if !slices.Contains(g.Client.RedirectURIs, a.Request.RedirectURI) {
		fail(authstate.PollInvalidGrant)
		return
	}
	for _, scope := range a.Request.Scopes {
		if !slices.Contains(g.Client.AllowedScopes, scope) {
			fail(authstate.PollInvalidGrant)
			return
		}
	}
	user, e := (authusers.Store{DB: db}).ResolveVerified(ctx, a.Identity)
	if e != nil {
		fail(e)
		return
	}
	grant := authsessions.Grant{UserID: user.ID, ClientID: g.Client.ID, Resource: a.Request.Resource, Scopes: a.Request.Scopes}
	_, pair, e := (authsessions.Store{DB: db}).CreatePair(ctx, grant, signer)
	if e != nil {
		fail(e)
		return
	}
	_ = json.NewEncoder(w).Encode(struct {
		authsessions.Pair
		Type  string `json:"token_type"`
		Scope string `json:"scope"`
	}{pair, "Bearer", strings.Join(grant.Scopes, " ")})
}
