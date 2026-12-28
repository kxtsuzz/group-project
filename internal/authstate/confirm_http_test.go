package authstate

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type emptyKeys struct{}

func (emptyKeys) PublicKeys(context.Context) ([]authkeys.PublicKey, error) { return nil, nil }

type emptyUsers struct{}

func (emptyUsers) ByID(context.Context, string) (*authusers.User, error) { return nil, nil }

type infoOnly struct{ calls int }

func (f *infoOnly) Confirm(_ context.Context, code, act, actor string) (Confirmation, error) {
	f.calls++
	if act != "" || actor != "" {
		return Confirmation{}, ErrInvalidDevice
	}
	return Confirmation{Status: "pending", Scope: "core:read:write"}, nil
}
func TestConfirmReadAndRefusal(t *testing.T) {
	s := &infoOnly{}
	h := NewConfirmHandler("https://auth.example", emptyKeys{}, emptyUsers{}, s)
	for _, q := range []struct {
		m, path string
		want    int
	}{{"GET", "/oauth2/device/confirm?user_code=BCDF-2345", 200}, {"GET", "/oauth2/device/confirm?user_code=BCDF-2345&user_code=BCDF-2345", 400}, {"GET", "/oauth2/device/confirm?user_code=bad", 400}, {"POST", "/oauth2/device/confirm", 401}, {"HEAD", "/oauth2/device/confirm", 405}} {
		r := httptest.NewRequest(q.m, q.path, strings.NewReader("action=approve&user_code=BCDF-2345&user_id=forged"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != q.want {
			t.Errorf("%s status %d", q.m, w.Code)
		}
	}
	if s.calls != 1 {
		t.Fatal("unauthorized store access")
	}
}

type fixtureConfirmKeys struct{ key authkeys.PublicKey }

func (f fixtureConfirmKeys) PublicKeys(context.Context) ([]authkeys.PublicKey, error) {
	return []authkeys.PublicKey{f.key}, nil
}

type fixtureConfirmUser struct{ active bool }

func (f fixtureConfirmUser) ByID(_ context.Context, id string) (*authusers.User, error) {
	return &authusers.User{ID: id, Active: f.active}, nil
}

type captureConfirm struct{ actor, action string }

func (f *captureConfirm) Confirm(_ context.Context, _ string, action, actor string) (Confirmation, error) {
	f.actor = actor
	f.action = action
	return Confirmation{Status: "approved"}, nil
}
func TestConfirmVerifiedSubject(t *testing.T) {
	k, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	pub, e := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if e != nil {
		t.Fatal(e)
	}
	key := authkeys.SigningKey{KID: "qa", Algorithm: "RS256", IsActive: true, PrivatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})), PublicPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))}
	const issuer = "https://auth.example"
	for _, tc := range []struct {
		scope, aud string
		active     bool
		want       int
	}{{"core:read:write", issuer, true, 200}, {"core:read:write", issuer, false, 403}, {"mcp:read:write", issuer, true, 403}, {"core:read:write", issuer + "/mcp", true, 403}} {
		st := &captureConfirm{}
		h := NewConfirmHandler(issuer, fixtureConfirmKeys{authkeys.PublicKey{KID: key.KID, PEM: key.PublicPEM}}, fixtureConfirmUser{tc.active}, st)
		raw, e := (authsessions.JWTSigner{Issuer: issuer, Active: func(context.Context) (authkeys.SigningKey, error) { return key, nil }}).Sign(context.Background(), authsessions.Grant{ClientID: "test", UserID: "verified", Resource: tc.aud, Scopes: []string{tc.scope}}, time.Now())
		if e != nil {
			t.Fatal("fixture signer failed")
		}
		r := httptest.NewRequest("POST", "/oauth2/device/confirm", strings.NewReader("action=approve&user_id=forged&user_code=BCDF-2345"))
		r.Header.Set("Authorization", "Bearer "+raw)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want || (tc.want == 200 && (st.actor != "verified" || st.action != "approve")) || (tc.want != 200 && st.actor != "") {
			t.Fatal("incorrect authorization result")
		}
	}
}
