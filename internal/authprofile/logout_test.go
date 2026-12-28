package authprofile_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"kanban/internal/authkeys"
	"kanban/internal/authprofile"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type logoutLedger struct {
	calls  []string
	counts map[string]int64
	err    error
}

func (s *logoutLedger) RevokeAll(_ context.Context, id string) (int64, error) {
	s.calls = append(s.calls, id)
	if s.err != nil {
		return 0, s.err
	}
	n := s.counts[id]
	s.counts[id] = 0
	return n, nil
}
func TestLogoutAllContract(t *testing.T) {
	const issuer = "https://auth.example"
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := authkeys.PublicKey{KID: "logout-fixture", PEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}
	pair := authkeys.SigningKey{KID: pub.KID, Algorithm: "RS256", IsActive: true, PublicPEM: pub.PEM, PrivatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))}
	now := time.Now().UTC().Truncate(time.Second)
	mint := func(iss, aud, scope string, at time.Time) string {
		t.Helper()
		signer := authsessions.JWTSigner{Issuer: iss, Active: func(context.Context) (authkeys.SigningKey, error) { return pair, nil }}
		s, e := signer.Sign(context.Background(), authsessions.Grant{ClientID: "sample-client", UserID: "caller", Resource: aud, Scopes: []string{scope}}, at)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	good := mint(issuer, issuer, "core:read:write", now)
	for _, tc := range []struct {
		name, method, token, mode string
		status                    int
	}{
		{"logout twice", "POST", good, "", 200}, {"get", "GET", good, "", 405}, {"head", "HEAD", good, "", 405}, {"no token", "POST", "", "", 401}, {"expired", "POST", mint(issuer, issuer, "core:read:write", now.Add(-time.Hour)), "", 401}, {"wrong issuer", "POST", mint("https://other.example", issuer, "core:read:write", now), "", 401}, {"wrong audience", "POST", mint(issuer, "https://other.example", "core:read:write", now), "", 403}, {"wrong scope", "POST", mint(issuer, issuer, "mcp:read:write", now), "", 403}, {"blocked caller", "POST", good, "blocked", 403}, {"missing caller", "POST", good, "missing", 401}, {"user store failed", "POST", good, "users", 500}, {"keys unavailable", "POST", good, "keys", 500}, {"session store failed", "POST", good, "sessions", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := profileKeys{key: pub}
			users := profileUsers{records: map[string]*authusers.User{"caller": {ID: "caller", Active: tc.mode != "blocked", SystemRole: "user"}}}
			ledger := logoutLedger{counts: map[string]int64{"caller": 2, "other": 3}}
			failure := errors.New("fixture datastore unavailable")
			switch tc.mode {
			case "missing":
				delete(users.records, "caller")
			case "keys":
				keys.err = failure
			case "users":
				users.err = failure
			case "sessions":
				ledger.err = failure
			}
			handler := authprofile.NewLogoutHandler(issuer, keys, users, &ledger)
			request := func() *httptest.ResponseRecorder {
				req := httptest.NewRequest(tc.method, "/users/me/logout", strings.NewReader(`{"user_id":"other"}`))
				req.Header.Set("Content-Type", "application/json")
				if tc.token != "" {
					req.Header.Set("Authorization", "Bearer "+tc.token)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				return w
			}
			w := request()
			if w.Code != tc.status {
				t.Fatalf("status %d; want %d", w.Code, tc.status)
			}
			if w.Code == 405 && w.Header().Get("Allow") != "POST" {
				t.Fatal("expected Allow: POST")
			}
			if tc.status == 200 {
				check := func(w *httptest.ResponseRecorder, n int64) {
					t.Helper()
					var got map[string]int64
					if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 {
						t.Fatal("unexpected logout response")
					}
					if actual, ok := got["deleted_sessions"]; !ok || actual != n {
						t.Fatalf("want deleted_sessions=%d", n)
					}
				}
				check(w, 2)
				check(request(), 0)
				if len(ledger.calls) != 2 || ledger.calls[0] != "caller" || ledger.calls[1] != "caller" || ledger.counts["other"] != 3 {
					t.Fatal("wrong logout subject")
				}
			} else if tc.mode == "sessions" {
				if len(ledger.calls) != 1 || ledger.calls[0] != "caller" {
					t.Fatal("expected store failure for verified subject")
				}
			} else if len(ledger.calls) != 0 {
				t.Fatal("revocation called before authorization")
			}
		})
	}
}
