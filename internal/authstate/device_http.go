package authstate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"kanban/internal/authclients"
	"kanban/internal/authsessions"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type RegisteredClients interface {
	AuthenticateRegistered(context.Context, string, []string) (authclients.Client, error)
}
type DeviceStarter interface {
	Start(context.Context, DeviceInput) (DeviceCodes, error)
}

// NewDeviceAuthorization handles issuance only, not confirmation or token polling.
func NewDeviceAuthorization(issuer string, clients RegisteredClients, state DeviceStarter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		if r.Method != "POST" {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fail := func(status int, err string) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err})
		}
		if !authsessions.ValidIssuer(issuer) || clients == nil || state == nil {
			fail(500, "server_error")
			return
		}
		if len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			fail(400, "invalid_request")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		if r.ParseForm() != nil {
			fail(400, "invalid_request")
			return
		}
		p := r.PostForm
		one := func(k string) string {
			v := p[k]
			if len(v) != 1 {
				return ""
			}
			return v[0]
		}
		id := one("client_id")
		if strings.TrimSpace(id) == "" {
			fail(400, "invalid_request")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		c, e := clients.AuthenticateRegistered(ctx, id, p["client_secret"])
		if e != nil {
			switch {
			case errors.Is(e, authclients.ErrInvalidCredentials):
				fail(400, "invalid_client")
			case errors.Is(e, authclients.ErrUnexpectedSecret):
				fail(400, "invalid_request")
			default:
				fail(500, "server_error")
			}
			return
		}
		if !slices.Contains(c.GrantTypes, "urn:ietf:params:oauth:grant-type:device_code") {
			fail(400, "unauthorized_client")
			return
		}
		ch := one("code_challenge")
		d, e := base64.RawURLEncoding.Strict().DecodeString(ch)
		if one("code_challenge_method") != "S256" || e != nil || len(d) != 32 || base64.RawURLEncoding.EncodeToString(d) != ch {
			fail(400, "invalid_request")
			return
		}
		res := one("resource")
		if res == "" {
			fail(400, "invalid_request")
			return
		}
		if res != issuer && res != issuer+"/mcp" && res != "urn:core:internal" {
			fail(400, "invalid_target")
			return
		}
		scope := "core:read:write"
		if v, ok := p["scope"]; ok {
			if len(v) != 1 {
				fail(400, "invalid_request")
				return
			}
			scope = v[0]
		}
		var allowed []string
		seen := map[string]bool{}
		for _, s := range strings.Split(scope, " ") {
			if seen[s] || (s != "core:read:write" && s != "admin:read:write" && s != "mcp:read:write") {
				fail(400, "invalid_scope")
				return
			}
			seen[s] = true
			if slices.Contains(c.AllowedScopes, s) {
				allowed = append(allowed, s)
			}
		}
		if len(allowed) == 0 {
			fail(400, "invalid_scope")
			return
		}
		codes, e := state.Start(ctx, DeviceInput{ClientID: c.ID, ClientName: c.Name, Resource: res, Scope: strings.Join(allowed, " "), Challenge: ch, Method: "S256"})
		if e != nil {
			fail(500, "server_error")
			return
		}
		uri := issuer + "/oauth2/device/confirm"
		_ = json.NewEncoder(w).Encode(map[string]any{"device_code": codes.DeviceCode, "user_code": codes.UserCode, "verification_uri": uri, "verification_uri_complete": uri + "?" + url.Values{"user_code": {codes.UserCode}}.Encode(), "expires_in": 300, "interval": 5})
	})
}
