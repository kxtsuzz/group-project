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

type adminReadUsers struct {
	profileUsers
	rows    []authusers.User
	listErr error
}

func (a adminReadUsers) List(context.Context) ([]authusers.User, error) { return a.rows, a.listErr }
func TestAdminReadContract(t *testing.T) {
	const issuer = "https://auth.example"
	now := time.Now().UTC().Truncate(time.Second)
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	der, e := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if e != nil {
		t.Fatal(e)
	}
	pub := authkeys.PublicKey{KID: "sample-admin", PEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}
	pair := authkeys.SigningKey{KID: pub.KID, IsActive: true, Algorithm: "RS256", PrivatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), PublicPEM: pub.PEM}
	mint := func(iss, aud, scope string, at time.Time) string {
		t.Helper()
		sig := authsessions.JWTSigner{Issuer: iss, Active: func(context.Context) (authkeys.SigningKey, error) { return pair, nil }}
		raw, err := sig.Sign(context.Background(), authsessions.Grant{ClientID: "client", UserID: "caller", Resource: aud, Scopes: []string{scope}}, at)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	good := mint(issuer, issuer, "admin:read:write", now)
	for _, tc := range []struct {
		name, path, method, token, mode string
		status                          int
	}{
		{"list", "/admin/users", "GET", good, "", 200}, {"empty list", "/admin/users", "GET", good, "empty", 200}, {"blocked target", "/admin/users/target", "GET", good, "", 200}, {"not found", "/admin/users/missing", "GET", good, "", 404},
		{"head list", "/admin/users", "HEAD", good, "", 405}, {"post detail", "/admin/users/target", "POST", good, "", 405}, {"no JWT", "/admin/users", "GET", "", "", 401}, {"expired", "/admin/users/target", "GET", mint(issuer, issuer, "admin:read:write", now.Add(-time.Hour)), "", 401}, {"issuer", "/admin/users", "GET", mint("https://other.example", issuer, "admin:read:write", now), "", 401}, {"audience", "/admin/users", "GET", mint(issuer, "https://other.example", "admin:read:write", now), "", 403}, {"scope missing", "/admin/users/target", "GET", mint(issuer, issuer, "core:read:write", now), "", 403}, {"ordinary user", "/admin/users", "GET", good, "user", 403}, {"project owner", "/admin/users/target", "GET", good, "owner", 403}, {"blocked admin", "/admin/users", "GET", good, "blocked", 403}, {"lookup error", "/admin/users/target", "GET", good, "dbError", 500}, {"list error", "/admin/users", "GET", good, "listError", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			admin := authusers.User{ID: "caller", SystemRole: "admin", Active: tc.mode != "blocked"}
			if tc.mode == "user" || tc.mode == "owner" {
				admin.SystemRole = tc.mode
			}
			target := authusers.User{ID: "target", IDP: "github", IDPUserID: "sample-id", DisplayName: "Example", SystemRole: "user", Active: false, CreatedAt: now, UpdatedAt: now}
			store := adminReadUsers{profileUsers: profileUsers{records: map[string]*authusers.User{"caller": &admin, "target": &target}}, rows: []authusers.User{target}}
			switch tc.mode {
			case "empty":
				store.rows = nil
			case "dbError":
				store.err = errors.New("private-fixture-detail")
			case "listError":
				store.listErr = errors.New("private-fixture-detail")
			}
			h := authprofile.NewAdminReadHandler(issuer, profileKeys{key: pub}, store)
			r := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d", w.Code, tc.status)
			}
			if w.Code == 405 && w.Header().Get("Allow") != "GET" {
				t.Fatal("missing Allow GET")
			}
			if strings.Contains(w.Body.String(), "private-fixture-detail") {
				t.Fatal("internal error disclosed")
			}
			if w.Code != 200 {
				return
			}
			if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("admin response must not be cached")
			}
			var obj map[string]any
			if tc.path == "/admin/users" {
				var rows []map[string]any
				if e := json.Unmarshal(w.Body.Bytes(), &rows); e != nil || rows == nil {
					t.Fatal("expected non-null JSON array")
				}
				if tc.mode == "empty" {
					if len(rows) != 0 {
						t.Fatal("expected empty list")
					}
					return
				}
				if len(rows) != 1 {
					t.Fatal("expected one row")
				}
				obj = rows[0]
			} else if json.Unmarshal(w.Body.Bytes(), &obj) != nil {
				t.Fatal("expected JSON object")
			}
			if len(obj) != 8 {
				t.Fatal("wrong number of DTO fields")
			}
			for k, v := range map[string]any{"user_id": target.ID, "idp": target.IDP, "idp_user_id": target.IDPUserID, "display_name": target.DisplayName, "system_role": target.SystemRole, "active": false} {
				if obj[k] != v {
					t.Errorf("wrong field %s", k)
				}
			}
			for _, k := range []string{"created_at", "updated_at"} {
				v, ok := obj[k].(string)
				timestamp, err := time.Parse(time.RFC3339Nano, v)
				if !ok || err != nil || !timestamp.Equal(now) {
					t.Errorf("wrong timestamp field %s", k)
				}
			}
		})
	}
}
