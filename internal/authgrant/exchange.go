package authgrant

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"kanban/internal/authclients"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
)

const accessType = "urn:ietf:params:oauth:token-type:access_token"
const internalCore = "urn:core:internal"

type exchangeReply struct {
	Access  string `json:"access_token"`
	Issued  string `json:"issued_token_type"`
	Type    string `json:"token_type"`
	Expires int    `json:"expires_in"`
	Scope   string `json:"scope"`
}

func (exchangeReply) String() string     { return "redacted exchange result" }
func (e exchangeReply) GoString() string { return e.String() }

// NewExchangeHandler is deliberately not mounted: the shared token endpoint must
// dispatch all enabled grants before it is exposed. Inputs come only from POST.
func NewExchangeHandler(issuer string, db *sql.DB) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Content-Type", "application/json")
		fail := func(status int, code string) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
		}
		if r.Method != "POST" {
			w.Header().Set("Allow", "POST")
			fail(405, "invalid_request")
			return
		}
		mt, params, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if len(r.Header.Values("Content-Type")) != 1 || len(params) != 0 || e != nil || mt != "application/x-www-form-urlencoded" {
			fail(400, "invalid_request")
			return
		}
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if e != nil {
			fail(400, "invalid_request")
			return
		}
		p, e := url.ParseQuery(string(b))
		if e != nil {
			fail(400, "invalid_request")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		if db == nil {
			fail(500, "server_error")
			return
		}
		common, e := Prepare(ctx, p, authclients.Store{DB: db})
		if e == nil && common.Kind != Exchange {
			e = UnsupportedGrant
		}
		var result exchangeReply
		if e == nil {
			result, e = exchange(ctx, issuer, db, common.Client, p)
		}
		if e != nil {
			var code Rejection
			if errors.As(e, &code) {
				fail(400, string(code))
			} else {
				fail(500, "server_error")
			}
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	})
}
func exchange(ctx context.Context, issuer string, db *sql.DB, c authclients.Client, p url.Values) (exchangeReply, error) {
	var zero exchangeReply
	for _, k := range []string{"subject_token", "subject_token_type", "resource"} {
		if len(p[k]) != 1 || p.Get(k) == "" {
			return zero, InvalidRequest
		}
	}
	for _, k := range []string{"actor_token", "actor_token_type"} {
		if p.Has(k) {
			return zero, InvalidRequest
		}
	}
	if p.Get("subject_token_type") != accessType {
		return zero, InvalidRequest
	}
	target := p.Get("resource")
	if target != issuer && target != internalCore {
		return zero, Rejection("invalid_target")
	}
	if v, ok := p["requested_token_type"]; ok && (len(v) != 1 || v[0] != accessType) {
		return zero, InvalidRequest
	}
	keyStore := authkeys.Store{DB: db}
	keys, e := keyStore.PublicKeys(ctx)
	if e != nil {
		return zero, e
	}
	var cl authsessions.AccessClaims
	// Never trust an audience taken from unverified input. Only the three local
	// resource identifiers may supply the subject token.
	now := time.Now().UTC()
	for _, source := range []string{issuer + "/mcp", issuer, internalCore} {
		cl, e = authsessions.VerifyAccess(p.Get("subject_token"), issuer, source, now, keys)
		if !errors.Is(e, authsessions.ErrWrongAudience) {
			break
		}
	}
	if e != nil || cl.ClientID != c.ID {
		return zero, Rejection("invalid_grant")
	}
	original := strings.Fields(cl.Scope)
	eligible := func(v string) bool {
		return slices.Contains(original, v) && slices.Contains(c.AllowedScopes, v) && (v == "core:read:write" || target == issuer && v == "admin:read:write")
	}
	var granted []string
	if v, ok := p["scope"]; ok {
		if len(v) != 1 {
			return zero, Rejection("invalid_scope")
		}
		for _, s := range strings.Split(v[0], " ") {
			if !eligible(s) || slices.Contains(granted, s) {
				return zero, Rejection("invalid_scope")
			}
			granted = append(granted, s)
		}
	} else {
		for _, s := range original {
			if eligible(s) {
				granted = append(granted, s)
			}
		}
	}
	if len(granted) == 0 {
		return zero, Rejection("invalid_scope")
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	var active bool
	e = tx.QueryRowContext(ctx, "SELECT active FROM auth_users WHERE user_id=$1 FOR SHARE", cl.Subject).Scan(&active)
	if errors.Is(e, sql.ErrNoRows) || e == nil && !active {
		return zero, Rejection("invalid_grant")
	}
	if e != nil {
		return zero, e
	}
	token, e := (authsessions.JWTSigner{Issuer: issuer}).SignInTx(ctx, tx, authsessions.Grant{ClientID: c.ID, UserID: cl.Subject, Resource: target, Scopes: granted}, now)
	if e != nil {
		return zero, e
	}
	if e = tx.Commit(); e != nil {
		return zero, e
	}
	return exchangeReply{token, accessType, "Bearer", 300, strings.Join(granted, " ")}, nil
}
