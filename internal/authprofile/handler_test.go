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

type profileKeys struct {
	key authkeys.PublicKey
	err error
}

func (k profileKeys) PublicKeys(context.Context) ([]authkeys.PublicKey, error) {
	return []authkeys.PublicKey{k.key}, k.err
}

type profileUsers struct {
	records map[string]*authusers.User
	err     error
}

func (u profileUsers) ByID(_ context.Context, id string) (*authusers.User, error) {
	return u.records[id], u.err
}
func TestProfileContract(t *testing.T) {
	const issuer = "https://profiles.example"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := authkeys.PublicKey{KID: "sample", PEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}
	signer := authsessions.JWTSigner{Issuer: issuer, Active: func(context.Context) (authkeys.SigningKey, error) {
		return authkeys.SigningKey{KID: pub.KID, Algorithm: "RS256", PrivatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), PublicPEM: pub.PEM, IsActive: true}, nil
	}}
	now := time.Now().UTC().Truncate(time.Second)
	token := func(aud, scope string, at time.Time) string {
		t.Helper()
		raw, e := signer.Sign(context.Background(), authsessions.Grant{ClientID: "app", UserID: "caller", Resource: aud, Scopes: []string{scope}}, at)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	good := token(issuer, "core:read:write", now)
	for _, tc := range []struct {
		name, method, path, token, mode string
		status                          int
	}{
		{"me", "GET", "/users/me", good, "", 200}, {"target", "GET", "/users/target", good, "", 200}, {"blocked target", "GET", "/users/target", good, "blockedTarget", 200},
		{"head", "HEAD", "/users/me", good, "", 405}, {"post", "POST", "/users/target", good, "", 405}, {"missing token", "GET", "/users/me", "", "", 401}, {"invalid token", "GET", "/users/target", "invalid", "", 401}, {"expired", "GET", "/users/me", token(issuer, "core:read:write", now.Add(-time.Hour)), "", 401},
		{"wrong audience", "GET", "/users/me", token("https://other.example", "core:read:write", now), "", 403}, {"missing scope", "GET", "/users/target", token(issuer, "mcp:read:write", now), "", 403}, {"unknown caller", "GET", "/users/target", good, "noCaller", 401}, {"blocked caller", "GET", "/users/me", good, "blockedCaller", 403}, {"missing target", "GET", "/users/missing", good, "", 404}, {"user store error", "GET", "/users/me", good, "userError", 500}, {"key store error", "GET", "/users/me", good, "keyError", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := authusers.User{ID: "caller", IDP: "github", IDPUserID: "private-fixture", DisplayName: "Tester", SystemRole: "user", Active: tc.mode != "blockedCaller", CreatedAt: now}
			target := authusers.User{ID: "target", DisplayName: "Second", Active: tc.mode != "blockedTarget", IDPUserID: "private-fixture"}
			users := profileUsers{records: map[string]*authusers.User{"caller": &caller, "target": &target}}
			keys := profileKeys{key: pub}
			if tc.mode == "noCaller" {
				delete(users.records, "caller")
			}
			if tc.mode == "userError" {
				users.err = errors.New("private-fixture")
			}
			if tc.mode == "keyError" {
				keys.err = errors.New("private-fixture")
			}
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			out := httptest.NewRecorder()
			authprofile.NewHandler(issuer, keys, users).ServeHTTP(out, req)
			if out.Code != tc.status {
				t.Fatalf("status %d want %d", out.Code, tc.status)
			}
			if strings.Contains(out.Body.String(), "private-fixture") {
				t.Fatal("private fixture leaked")
			}
			if out.Code == 405 && out.Header().Get("Allow") != "GET" {
				t.Fatal("missing Allow: GET")
			}
			if out.Code != 200 {
				return
			}
			var v map[string]any
			if err := json.Unmarshal(out.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
			if tc.path == "/users/me" {
				if len(v) != 5 || v["user_id"] != "caller" || v["display_name"] != "Tester" || v["idp"] != "github" || v["system_role"] != "user" || v["created_at"] == nil {
					t.Fatal("unexpected self DTO")
				}
			} else {
				display, ok := v["display_name"].(string)
				if !ok || len(v) != 2 || v["user_id"] != "target" || strings.TrimSpace(strings.TrimSuffix(display, "(заблокирован)")) != "Second" || strings.HasSuffix(display, "(заблокирован)") != (tc.mode == "blockedTarget") {
					t.Fatal("unexpected target DTO")
				}
			}
		})
	}
}
