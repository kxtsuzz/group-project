package authgrant

import (
	"context"
	"encoding/json"
	"errors"
	"kanban/internal/authsessions"
	"kanban/internal/authstate"
	"net/http"
	"slices"
	"strings"
	"time"
)

type DevicePoller interface {
	Poll(context.Context, authstate.PollInput) (authsessions.Grant, error)
}
type DevicePairIssuer interface {
	CreatePair(context.Context, authsessions.Grant, authsessions.AccessSigner) (authsessions.Session, authsessions.Pair, error)
}

// NewDeviceGrantHandler redeems a device code after approval.
func NewDeviceGrantHandler(clients ClientSource, poller DevicePoller, pairs DevicePairIssuer, signer authsessions.AccessSigner) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		if r.Method != "POST" {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fail := func(n int, v string) { w.WriteHeader(n); _ = json.NewEncoder(w).Encode(map[string]string{"error": v}) }
		if len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			fail(400, "invalid_request")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		if r.ParseForm() != nil {
			fail(400, "invalid_request")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		g, e := Prepare(ctx, r.PostForm, clients)
		if e != nil {
			var x Rejection
			if errors.As(e, &x) {
				fail(400, x.Error())
			} else {
				fail(500, "server_error")
			}
			return
		}
		if g.Kind != Device {
			fail(400, "unsupported_grant_type")
			return
		}
		one := func(k string) string {
			v := r.PostForm[k]
			if len(v) != 1 {
				return ""
			}
			return v[0]
		}
		code, v, res := one("device_code"), one("code_verifier"), one("resource")
		if code == "" || v == "" {
			fail(400, "invalid_request")
			return
		}
		if res == "" {
			fail(400, "invalid_target")
			return
		}
		if poller == nil || pairs == nil || signer == nil {
			fail(500, "server_error")
			return
		}
		grant, e := poller.Poll(ctx, authstate.PollInput{ClientID: g.Client.ID, DeviceCode: code, Verifier: v, Resource: res})
		if e != nil {
			var pe authstate.PollError
			if errors.As(e, &pe) {
				switch pe {
				case authstate.PollInvalidRequest, authstate.PollInvalidGrant, authstate.PollInvalidTarget, authstate.PollPending, authstate.PollSlow, authstate.PollDenied, authstate.PollExpired:
					fail(400, pe.Error())
					return
				}
			}
			fail(500, "server_error")
			return
		}
		if grant.Validate() != nil || grant.ClientID != g.Client.ID || grant.Resource != res {
			fail(500, "server_error")
			return
		}
		for _, scope := range grant.Scopes {
			if !slices.Contains(g.Client.AllowedScopes, scope) {
				fail(400, "invalid_scope")
				return
			}
		}
		_, p, e := pairs.CreatePair(ctx, grant, signer)
		if errors.Is(e, authsessions.ErrAccessDenied) {
			fail(400, "invalid_grant")
			return
		}
		if e != nil {
			fail(500, "server_error")
			return
		}
		_ = json.NewEncoder(w).Encode(struct {
			authsessions.Pair
			TokenType string `json:"token_type"`
			Scope     string `json:"scope"`
		}{p, "Bearer", strings.Join(grant.Scopes, " ")})
	})
}
