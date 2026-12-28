package authstate

import (
	"context"
	"errors"
	"kanban/internal/authclients"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type fixtureClient struct {
	grant string
	err   error
}

func (f fixtureClient) AuthenticateRegistered(context.Context, string, []string) (authclients.Client, error) {
	return authclients.Client{ID: "id", Name: "demo", GrantTypes: []string{f.grant}, AllowedScopes: []string{"core:read:write"}}, f.err
}

type fixtureStarter struct {
	calls int
	err   error
}

func (f *fixtureStarter) Start(_ context.Context, in DeviceInput) (DeviceCodes, error) {
	f.calls++
	if !valid(in) || in.Scope != "core:read:write" {
		return DeviceCodes{}, errors.New("invalid state call")
	}
	return DeviceCodes{"synthetic-device", "BCDF-2345"}, f.err
}
func TestDeviceHTTP(t *testing.T) {
	base := url.Values{"client_id": {"id"}, "code_challenge_method": {"S256"}, "code_challenge": {specimen().Challenge}, "resource": {"urn:core:internal"}}
	for _, tc := range []struct {
		name, method, query, ct, grant string
		ce, se                         error
		want                           int
		marker                         string
	}{
		{"valid", "POST", "", "application/x-www-form-urlencoded", "yes", nil, nil, 200, "verification_uri_complete"}, {"scope intersection", "POST", "&scope=mcp%3Aread%3Awrite+core%3Aread%3Awrite", "application/x-www-form-urlencoded", "yes", nil, nil, 200, "expires_in"}, {"method", "GET", "", "", "", nil, nil, 405, ""}, {"duplicate", "POST", "&client_id=x", "application/x-www-form-urlencoded", "yes", nil, nil, 400, "invalid_request"}, {"target", "POST", "&scope=", "application/x-www-form-urlencoded", "yes", nil, nil, 400, "invalid_scope"}, {"media", "POST", "", "application/json", "yes", nil, nil, 400, "invalid_request"}, {"secret", "POST", "", "application/x-www-form-urlencoded", "yes", authclients.ErrInvalidCredentials, nil, 400, "invalid_client"}, {"grant", "POST", "", "application/x-www-form-urlencoded", "no", nil, nil, 400, "unauthorized_client"}, {"store down", "POST", "", "application/x-www-form-urlencoded", "yes", nil, errors.New("private fixture"), 500, "server_error"}} {
		t.Run(tc.name, func(t *testing.T) {
			g := tc.grant
			if g == "yes" {
				g = "urn:ietf:params:oauth:grant-type:device_code"
			}
			st := &fixtureStarter{err: tc.se}
			h := NewDeviceAuthorization("https://auth.example", fixtureClient{g, tc.ce}, st)
			r := httptest.NewRequest(tc.method, "/oauth2/device/authorize", strings.NewReader(base.Encode()+tc.query))
			r.Header.Set("Content-Type", tc.ct)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want || !strings.Contains(w.Body.String(), tc.marker) || strings.Contains(w.Body.String(), "private fixture") {
				t.Fatal("wrong HTTP response")
			}
			if tc.want < 500 && tc.want != 200 && st.calls != 0 {
				t.Fatal("state called on rejected request")
			}
		})
	}
}
