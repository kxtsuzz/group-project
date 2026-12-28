package authsessions

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"kanban/internal/authkeys"
)

func testSigningPair(t *testing.T, kid string) (authkeys.SigningKey, authkeys.PublicKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	public := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
	private := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	return authkeys.SigningKey{KID: kid, Algorithm: "RS256", IsActive: true, PublicPEM: public, PrivatePEM: private}, authkeys.PublicKey{KID: kid, PEM: public}
}

func TestJWTAccessContract(t *testing.T) {
	const issuer = "https://auth.example"
	now := time.Unix(1800000000, 0).UTC()
	grant := Grant{ClientID: "example-client", UserID: "example-user", Resource: "https://core.example/tasks", Scopes: []string{"core:read:write", "mcp:read:write"}}
	signing, public := testSigningPair(t, "sample-active")
	signer := JWTSigner{Issuer: issuer, Active: func(context.Context) (authkeys.SigningKey, error) { return signing, nil }}
	raw, err := signer.Sign(context.Background(), grant, now)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		t.Fatal("expected compact JWS")
	}
	decode := func(part string) map[string]any {
		t.Helper()
		b, err := base64.RawURLEncoding.DecodeString(part)
		if err != nil {
			t.Fatal(err)
		}
		var values map[string]any
		d := json.NewDecoder(strings.NewReader(string(b)))
		d.UseNumber()
		if err := d.Decode(&values); err != nil {
			t.Fatal(err)
		}
		return values
	}
	head := decode(parts[0])
	if head["kid"] != public.KID || head["typ"] != "JWT" || head["alg"] != "RS256" {
		t.Fatal("unexpected signing header")
	}
	payload := decode(parts[1])
	for k, want := range map[string]string{"iss": issuer, "aud": grant.Resource, "sub": grant.UserID, "client_id": grant.ClientID, "scope": strings.Join(grant.Scopes, " ")} {
		if got, ok := payload[k].(string); !ok || got != want {
			t.Errorf("%s must be the expected string", k)
		}
	}
	for k, want := range map[string]int64{"iat": now.Unix(), "exp": now.Unix() + 300} {
		n, ok := payload[k].(json.Number)
		if !ok {
			t.Fatalf("%s must be a JSON number", k)
		}
		v, err := n.Int64()
		if err != nil || v != want {
			t.Errorf("%s must be the expected Unix second", k)
		}
	}
	id, ok := payload["jti"].(string)
	if !ok {
		t.Fatal("missing string jti")
	}
	idBytes, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil || len(idBytes) != 16 {
		t.Fatal("expected 16-byte raw-base64url jti")
	}
	_, other := testSigningPair(t, public.KID)
	for _, tc := range []struct {
		name, iss, aud string
		at             time.Time
		pub            authkeys.PublicKey
		valid          bool
	}{
		{"issued", issuer, grant.Resource, now, public, true},
		{"last valid second", issuer, grant.Resource, now.Add(299 * time.Second), public, true},
		{"expiry boundary", issuer, grant.Resource, now.Add(300 * time.Second), public, false},
		{"other issuer", "https://other.example", grant.Resource, now, public, false},
		{"other audience", issuer, "https://other.example/tasks", now, public, false},
		{"other public key", issuer, grant.Resource, now, other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims, err := VerifyAccess(raw, tc.iss, tc.aud, tc.at, []authkeys.PublicKey{tc.pub})
			if (err == nil) != tc.valid {
				t.Fatalf("VerifyAccess success=%t, want %t", err == nil, tc.valid)
			}
			if tc.valid && (claims.Subject != grant.UserID || claims.JTI != id || claims.ExpiresAt-claims.IssuedAt != 300) {
				t.Error("verified claims do not match issued claims")
			}
		})
	}
}
