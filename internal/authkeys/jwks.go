package authkeys

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"time"
)

type publicJWK struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// NewJWKSHandler publishes only the public components of the signing keys.
func NewJWKSHandler(store interface {
	PublicKeys(context.Context) ([]PublicKey, error)
}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fail := func(message string) {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error_description": message})
		}
		const unavailable = "Не удалось получить ключи подписи"
		if store == nil {
			fail(unavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		rows, err := store.PublicKeys(ctx)
		if err != nil {
			fail(unavailable)
			return
		}
		if len(rows) == 0 {
			fail("Ключи подписи не инициализированы")
			return
		}
		keys := make([]publicJWK, 0, len(rows))
		seen := make(map[string]bool, len(rows))
		for _, row := range rows {
			block, rest := pem.Decode([]byte(row.PEM))
			if block == nil || strings.TrimSpace(string(rest)) != "" || row.KID == "" || seen[row.KID] {
				fail(unavailable)
				return
			}
			var pub *rsa.PublicKey
			switch block.Type {
			case "PUBLIC KEY":
				parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
				if err == nil {
					pub, _ = parsed.(*rsa.PublicKey)
				}
			case "RSA PUBLIC KEY":
				pub, _ = x509.ParsePKCS1PublicKey(block.Bytes)
			}
			if pub == nil || pub.N == nil || pub.N.Sign() <= 0 || pub.E != 65537 {
				fail(unavailable)
				return
			}
			seen[row.KID] = true
			keys = append(keys, publicJWK{Kty: "RSA", Use: "sig", Alg: "RS256", Kid: row.KID, N: base64.RawURLEncoding.EncodeToString(pub.N.Bytes()), E: "AQAB"})
		}
		_ = json.NewEncoder(w).Encode(struct {
			Keys []publicJWK `json:"keys"`
		}{keys})
	})
}
