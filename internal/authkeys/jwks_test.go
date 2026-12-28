package authkeys

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"mime"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type stubJWKSStore struct {
	keys []PublicKey
	err  error
}

func (s stubJWKSStore) PublicKeys(context.Context) ([]PublicKey, error) { return s.keys, s.err }

func TestJWKSPublishesAllPublicKeys(t *testing.T) {
	var records []PublicKey
	expected := map[string]map[string]string{}
	for _, id := range []string{"old", "current"} {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, PublicKey{KID: id, PEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))})
		expected[id] = map[string]string{"kid": id, "kty": "RSA", "alg": "RS256", "use": "sig", "n": base64.RawURLEncoding.EncodeToString(k.PublicKey.N.Bytes()), "e": "AQAB"}
	}
	recorder := httptest.NewRecorder()
	NewJWKSHandler(stubJWKSStore{keys: records}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/oauth2/jwks", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status: %d", recorder.Code)
	}
	typ, _, err := mime.ParseMediaType(recorder.Header().Get("Content-Type"))
	if err != nil || typ != "application/json" {
		t.Fatalf("Content-Type: %q", typ)
	}
	var payload map[string][]map[string]string
	parsed, parseErr := ParseJWKS(recorder.Body.Bytes())
	if parseErr != nil || !reflect.DeepEqual(parsed, records) {
		t.Fatal("published keys did not round trip")
	}
	if _, err := ParseJWKS([]byte(`{"keys":[]}`)); err == nil {
		t.Fatal("accepted empty key set")
	}
	if _, err := ParseJWKS([]byte(strings.ReplaceAll(recorder.Body.String(), "current", "old"))); err == nil {
		t.Fatal("accepted duplicate key id")
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload) != 1 || len(payload["keys"]) != len(expected) {
		t.Fatalf("unexpected JWKS envelope")
	}
	for _, key := range payload["keys"] {
		id := key["kid"]
		want, ok := expected[id]
		if !ok || !reflect.DeepEqual(key, want) {
			t.Errorf("unexpected JWK fields or values for kid %q", id)
		}
		delete(expected, id)
	}
	if len(expected) != 0 {
		t.Fatal("missing keys")
	}
}
func TestJWKSOnlyAcceptsGET(t *testing.T) {
	for _, method := range []string{http.MethodHead, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			w := httptest.NewRecorder()
			NewJWKSHandler(stubJWKSStore{}).ServeHTTP(w, httptest.NewRequest(method, "/oauth2/jwks", nil))
			if w.Code != 405 || w.Header().Get("Allow") != "GET" {
				t.Fatalf("status=%d Allow=%q", w.Code, w.Header().Get("Allow"))
			}
		})
	}
}
func TestJWKSEmptyStore(t *testing.T) {
	w := httptest.NewRecorder()
	NewJWKSHandler(stubJWKSStore{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/oauth2/jwks", nil))
	var got map[string]string
	want := map[string]string{"error_description": "Ключи подписи не инициализированы"}
	if w.Code != 500 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected empty-store error: status=%d body=%s", w.Code, w.Body.String())
	}
}
func TestJWKSErrorsDoNotExposeRepositoryData(t *testing.T) {
	const internal = "INTERNAL_TEST_MARKER"
	for name, store := range map[string]stubJWKSStore{"repository": {err: errors.New(internal)}, "invalid-public-pem": {keys: []PublicKey{{KID: "broken", PEM: internal}}}} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			NewJWKSHandler(store).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/oauth2/jwks", nil))
			if w.Code != 500 || strings.Contains(w.Body.String(), internal) {
				t.Fatalf("expected non-disclosing 500 response, got status %d", w.Code)
			}
		})
	}
}
