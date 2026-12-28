package authprofile_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"kanban/internal/authkeys"
	"kanban/internal/authprofile"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type patchFixture struct {
	profileUsers
	applied int
}

func (f *patchFixture) PatchByAdmin(_ context.Context, a, id string, p authusers.AdminPatch) (*authusers.User, error) {
	if a == id {
		return nil, authusers.ErrSelfForbidden
	}
	u := f.records[id]
	if u == nil {
		return nil, authusers.ErrTargetNotFound
	}
	f.applied++
	if p.Active != nil {
		u.Active = *p.Active
	}
	if p.DisplayName != nil {
		u.DisplayName = *p.DisplayName
	}
	if p.SystemRole != nil {
		u.SystemRole = *p.SystemRole
	}
	return u, nil
}
func TestAdminPatchContract(t *testing.T) {
	const iss = "https://auth.example"
	now := time.Now().UTC().Truncate(time.Second)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := authkeys.PublicKey{KID: "sample", PEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}
	pair := authkeys.SigningKey{KID: pub.KID, Algorithm: "RS256", IsActive: true, PublicPEM: pub.PEM, PrivatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))}
	mint := func(i, scope string, at time.Time) string {
		t.Helper()
		sig := authsessions.JWTSigner{Issuer: i, Active: func(context.Context) (authkeys.SigningKey, error) { return pair, nil }}
		raw, e := sig.Sign(context.Background(), authsessions.Grant{ClientID: "fixture", UserID: "caller", Resource: iss, Scopes: []string{scope}}, at)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	good := mint(iss, "admin:read:write", now)
	const rename = `{"display_name":"New name"}`
	for _, tc := range []struct {
		name, mode, body string
		status           int
	}{
		{"partial rename", "", rename, 200}, {"self", "self", rename, 403}, {"missing token", "noToken", rename, 401}, {"expired", "expired", rename, 401}, {"issuer", "issuer", rename, 401}, {"missing scope", "scope", rename, 403}, {"role", "role", rename, 403}, {"blocked", "blocked", rename, 403}, {"missing target", "missing", rename, 404}, {"media type", "media", rename, 415}, {"missing type", "noMedia", rename, 415}, {"empty body", "", "", 400}, {"broken JSON", "", "{", 400}, {"empty object", "", "{}", 400}, {"duplicate", "", "{\"active\":true,\"active\":false}", 400}, {"unknown", "", `{"active":false,"example":1}`, 400}, {"immutable", "", `{"user_id":"target"}`, 400}, {"null", "", `{"active":null}`, 400}, {"wrong display type", "", `{"display_name":2}`, 400}, {"wrong active type", "", `{"active":"true"}`, 400}, {"unknown role", "", `{"display_name":"New name","system_role":"manager"}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := authusers.User{ID: "target", IDP: "github", IDPUserID: "123", DisplayName: "Initial", SystemRole: "user", Active: true, CreatedAt: now, UpdatedAt: now}
			orig := u
			caller := authusers.User{ID: "caller", Active: tc.mode != "blocked", SystemRole: "admin"}
			if tc.mode == "role" {
				caller.SystemRole = "user"
			}
			f := patchFixture{profileUsers: profileUsers{records: map[string]*authusers.User{"caller": &caller, "target": &u}}}
			id := "target"
			token := good
			media := "application/json"
			switch tc.mode {
			case "self":
				id = "caller"
			case "missing":
				id = "missing"
			case "media":
				media = "text/plain"
			case "noMedia":
				media = ""
			case "noToken":
				token = ""
			case "expired":
				token = mint(iss, "admin:read:write", now.Add(-time.Hour))
			case "issuer":
				token = mint("https://other.example", "admin:read:write", now)
			case "scope":
				token = mint(iss, "core:read:write", now)
			}
			r := httptest.NewRequest("PATCH", "/admin/users/"+id, strings.NewReader(tc.body))
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
			if media != "" {
				r.Header.Set("Content-Type", media)
			}
			w := httptest.NewRecorder()
			authprofile.NewAdminPatchHandler(iss, profileKeys{key: pub}, &f).ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d want %d", w.Code, tc.status)
			}
			if tc.status != 200 {
				if f.applied != 0 || u != orig {
					t.Fatal("rejected patch changed target")
				}
				return
			}
			if f.applied != 1 || u.DisplayName != "New name" {
				t.Fatal("rename not applied exactly once")
			}
			expected := orig
			expected.DisplayName = "New name"
			if u != expected {
				t.Fatal("partial rename changed other fields")
			}
			var obj map[string]any
			if json.Unmarshal(w.Body.Bytes(), &obj) != nil || len(obj) != 8 {
				t.Fatal("expected eight-field DTO")
			}
			for _, k := range []string{"user_id", "idp", "idp_user_id", "display_name", "system_role", "active", "created_at", "updated_at"} {
				if _, ok := obj[k]; !ok {
					t.Errorf("missing field %s", k)
				}
			}
			if obj["display_name"] != u.DisplayName || obj["user_id"] != u.ID || obj["active"] != true {
				t.Fatal("response differs from updated target")
			}
		})
	}
}
