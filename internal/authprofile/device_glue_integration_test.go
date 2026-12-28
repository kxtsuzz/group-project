package authprofile_test

import (
	"context"
	"encoding/json"
	"errors"
	"kanban/internal/authclients"
	"kanban/internal/authgrant"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authstate"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type contractPoll struct {
	g   authsessions.Grant
	err error
}

func (p contractPoll) Poll(context.Context, authstate.PollInput) (authsessions.Grant, error) {
	return p.g, p.err
}

type watchedIssuer struct {
	s    authsessions.Store
	n    int
	fail bool
}

func (s *watchedIssuer) CreatePair(ctx context.Context, g authsessions.Grant, signer authsessions.AccessSigner) (authsessions.Session, authsessions.Pair, error) {
	s.n++
	if s.fail {
		return authsessions.Session{}, authsessions.Pair{}, errors.New("private failure")
	}
	return s.s.CreatePair(ctx, g, signer)
}
func verifyDeviceGlue(t *testing.T, ctx context.Context, clients authclients.Store, sessions authsessions.Store, signer authsessions.JWTSigner, keys authkeys.Store, uid, issuer string, now time.Time) {
	t.Helper()
	c, _, e := clients.Create(ctx, authclients.Registration{Name: "fixture-device", Type: "public", RedirectURIs: []string{"https://example.test/cb"}, GrantTypes: []string{string(authgrant.Device)}, AllowedScopes: []string{"core:read:write"}})
	if e != nil {
		t.Fatal("device client fixture failed")
	}
	g := authsessions.Grant{ClientID: c.ID, UserID: uid, Resource: issuer, Scopes: []string{"core:read:write"}}
	for _, tt := range []struct {
		poll      error
		writeFail bool
		want, n   int
		errCode   string
	}{{authstate.PollPending, false, 400, 0, "authorization_pending"}, {authstate.PollSlow, false, 400, 0, "slow_down"}, {authstate.PollDenied, false, 400, 0, "access_denied"}, {authstate.PollExpired, false, 400, 0, "expired_token"}, {authstate.PollInvalidGrant, false, 400, 0, "invalid_grant"}, {nil, true, 500, 1, "server_error"}, {nil, false, 200, 1, ""}} {
		pair := &watchedIssuer{s: sessions, fail: tt.writeFail}
		h := authgrant.NewDeviceGrantHandler(clients, contractPoll{g, tt.poll}, pair, signer)
		f := url.Values{"grant_type": {string(authgrant.Device)}, "client_id": {c.ID}, "device_code": {"fixture-code"}, "code_verifier": {strings.Repeat("a", 43)}, "resource": {issuer}, "scope": {"admin:read:write"}}
		r := httptest.NewRequest("POST", "/oauth2/token", strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var b map[string]any
		if json.Unmarshal(w.Body.Bytes(), &b) != nil || w.Code != tt.want || pair.n != tt.n {
			t.Fatal("wrong issuance state")
		}
		if tt.want != 200 {
			if len(b) != 1 || b["error"] != tt.errCode {
				t.Fatal("unexpected error data")
			}
			continue
		}
		at, _ := b["access_token"].(string)
		rt, _ := b["refresh_token"].(string)
		pub, e := keys.PublicKeys(ctx)
		if e != nil {
			t.Fatal("keys unavailable")
		}
		claims, e := authsessions.VerifyAccess(at, issuer, issuer, now, pub)
		if e != nil || claims.Subject != uid || claims.ClientID != c.ID || claims.Scope != "core:read:write" || b["scope"] != claims.Scope || b["token_type"] != "Bearer" || b["expires_in"] != float64(300) || rt == "" {
			t.Fatal("wrong issued pair")
		}
		if _, _, e = sessions.RotatePair(ctx, c.ID, rt, issuer, signer); e != nil {
			t.Fatal("refresh token not persisted")
		}
	}
}
