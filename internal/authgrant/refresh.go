package authgrant

import (
	"context"
	"encoding/json"
	"errors"
	"kanban/internal/authsessions"
	"net/http"
	"strings"
	"time"
)

type PairRotator interface {
	RotatePair(context.Context, string, string, string, authsessions.AccessSigner) (authsessions.Session, authsessions.Pair, error)
}

// NewRefreshHandler implements only the registered-client refresh branch of AUT-27/29.
func NewRefreshHandler(clients ClientSource, store PairRotator, signer authsessions.AccessSigner) http.Handler {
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
			var reject Rejection
			if errors.As(e, &reject) {
				fail(400, reject.Error())
			} else {
				fail(500, "server_error")
			}
			return
		}
		if g.Kind != Refresh {
			fail(400, "unsupported_grant_type")
			return
		}
		tokens := r.PostForm["refresh_token"]
		if len(tokens) != 1 || tokens[0] == "" {
			fail(400, "invalid_request")
			return
		}
		resource := ""
		if v := r.PostForm["resource"]; len(v) == 1 {
			resource = v[0]
		}
		// AUT-29 steps 2–4 look up the grant and check expiry before checking resource.
		// The store classifies missing/duplicate/empty resource as ErrInvalidInput.
		if store == nil || signer == nil {
			fail(500, "server_error")
			return
		}
		sess, p, e := store.RotatePair(ctx, g.Client.ID, tokens[0], resource, signer)
		switch {
		case errors.Is(e, authsessions.ErrInvalidInput):
			fail(400, "invalid_request")
		case errors.Is(e, authsessions.ErrInvalidGrant):
			fail(400, "invalid_grant")
		case errors.Is(e, authsessions.ErrInvalidTarget):
			fail(400, "invalid_target")
		case errors.Is(e, authsessions.ErrAccessDenied):
			w.WriteHeader(403)
			_ = json.NewEncoder(w).Encode(map[string]string{"error_description": "access_denied"})
		case e != nil:
			fail(500, "server_error")
		default:
			_ = json.NewEncoder(w).Encode(struct {
				authsessions.Pair
				TokenType string `json:"token_type"`
				Scope     string `json:"scope"`
			}{p, "Bearer", strings.Join(sess.Scopes, " ")})
		}
	})
}
