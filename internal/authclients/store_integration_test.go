package authclients

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func TestRegistrationPostgres(t *testing.T) {
	dsn := os.Getenv("TASKCLOUD_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit disposable TASKCLOUD_TEST_POSTGRES_DSN")
	}
	var n [16]byte
	if _, err := rand.Read(n[:]); err != nil {
		t.Fatal(err)
	}
	ns := "taskcloud_clients_test_" + hex.EncodeToString(n[:])
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, e := url.Parse(dsn)
		if e != nil {
			t.Fatal("invalid test DSN")
		}
		q := u.Query()
		q.Set("search_path", ns)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + ns
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal("cannot open test database")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, e = db.ExecContext(ctx, "CREATE SCHEMA "+ns); e != nil {
		t.Fatal("cannot create isolated test schema")
	}
	defer func() {
		cc, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		for _, q := range []string{"DROP TABLE IF EXISTS " + ns + ".oauth_clients RESTRICT", "DROP SCHEMA " + ns + " RESTRICT"} {
			if _, e := db.ExecContext(cc, q); e != nil {
				t.Error("test schema cleanup failed")
				return
			}
		}
	}()
	var current string
	if e = db.QueryRowContext(ctx, "select current_schema()").Scan(&current); e != nil || current != ns {
		t.Fatal("test schema not selected")
	}
	s := Store{DB: db}
	if e = s.Initialize(ctx); e != nil {
		t.Fatal("initialize failed")
	}
	check32 := func(x string) {
		t.Helper()
		b, e := base64.RawURLEncoding.Strict().DecodeString(x)
		if e != nil || len(b) != 32 {
			t.Fatal("bad opaque identifier or secret format")
		}
	}
	for _, typ := range []string{"public", "confidential"} {
		desc := "integration"
		r := Registration{Name: "client", Type: typ, Description: &desc, RedirectURIs: []string{"https://example.com/callback"}, GrantTypes: []string{"authorization_code"}, AllowedScopes: []string{"core:read:write"}}
		c, secret, e := s.Create(ctx, r)
		if e != nil {
			t.Fatal("create failed")
		}
		check32(c.ID)
		var creds []string
		if typ == "confidential" {
			creds = []string{secret}
			if _, err := s.AuthenticateRegistered(ctx, c.ID, []string{"wrong-synthetic-secret"}); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatal("incorrect client secret accepted")
			}
		} else if _, err := s.AuthenticateRegistered(ctx, c.ID, []string{""}); !errors.Is(err, ErrUnexpectedSecret) {
			t.Fatal("unexpected public client secret")
		}
		if client, err := s.AuthenticateRegistered(ctx, c.ID, creds); err != nil || client.ID != c.ID {
			t.Fatal("registered client authentication failed")
		}
		var digest []byte
		if e = db.QueryRowContext(ctx, "SELECT client_secret_hash FROM oauth_clients WHERE client_id=$1", c.ID).Scan(&digest); e != nil {
			t.Fatal("query failed")
		}
		if typ == "public" {
			if secret != "" || digest != nil {
				t.Fatal("public client has secret")
			}
		} else {
			check32(secret)
			if secret == c.ID {
				t.Fatal("secret equals public ID")
			}
			h := sha256.Sum256([]byte(secret))
			if !bytes.Equal(digest, h[:]) {
				t.Fatal("unexpected stored digest")
			}
		}
		if e = s.Initialize(ctx); e != nil {
			t.Fatal("repeat initialization failed")
		}
		got, e := s.FindActive(ctx, c.ID)
		if e != nil || got == nil {
			t.Fatal("client not found")
		}
		wantMethod := "none"
		if typ == "confidential" {
			wantMethod = "client_secret_post"
		}
		if got.ID != c.ID || got.Name != r.Name || got.Type != typ || !reflect.DeepEqual(got.Description, r.Description) || !reflect.DeepEqual(got.RedirectURIs, r.RedirectURIs) || !reflect.DeepEqual(got.AllowedScopes, r.AllowedScopes) || !reflect.DeepEqual(got.GrantTypes, r.GrantTypes) || !reflect.DeepEqual(got.ResponseTypes, []string{"code"}) || got.TokenEndpointAuthMethod != wantMethod || !got.Active || got.CreatedAt.IsZero() || !got.UpdatedAt.Equal(got.CreatedAt) {
			t.Fatal("unexpected public client metadata")
		}
		j, e := json.Marshal(got)
		if e != nil || bytes.Contains(j, []byte("\"client_secret\"")) || bytes.Contains(j, []byte("\"client_secret_hash\"")) || (secret != "" && bytes.Contains(j, []byte(secret))) {
			t.Fatal("unexpected public JSON")
		}
		var fields map[string]json.RawMessage
		expected := []string{"client_id", "client_name", "client_type", "description", "redirect_uris", "grant_types", "allowed_scopes", "response_types", "token_endpoint_auth_method", "active", "created_at", "updated_at"}
		if err := json.Unmarshal(j, &fields); err != nil || len(fields) != len(expected) {
			t.Fatal("unexpected public JSON field set")
		}
		for _, name := range expected {
			if _, ok := fields[name]; !ok {
				t.Errorf("missing public field %s", name)
			}
		}
		if _, e = db.ExecContext(ctx, "UPDATE oauth_clients SET active=false WHERE client_id=$1", c.ID); e != nil {
			t.Fatal("fixture update failed")
		}
		if _, err := s.AuthenticateRegistered(ctx, c.ID, creds); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal("disabled client accepted")
		}
		for _, id := range []string{c.ID, "invalid!", base64.RawURLEncoding.EncodeToString(make([]byte, 32))} {
			if g, e := s.FindActive(ctx, id); e != nil || g != nil {
				t.Fatal("expected no active client")
			}
		}
	}
}
