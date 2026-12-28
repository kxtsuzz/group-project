package authkeys

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
)

// ParseJWKS accepts the public RS256 signing keys served by NewJWKSHandler.
func ParseJWKS(raw []byte) ([]PublicKey, error) {
	var doc struct {
		Keys []publicJWK `json:"keys"`
	}
	invalid := errors.New("invalid signing key set")
	if json.Unmarshal(raw, &doc) != nil || len(doc.Keys) == 0 {
		return nil, invalid
	}
	seen := map[string]bool{}
	var out []PublicKey
	for _, j := range doc.Keys {
		n, ne := base64.RawURLEncoding.Strict().DecodeString(j.N)
		if j.Kty != "RSA" || j.Use != "sig" || j.Alg != "RS256" || j.Kid == "" || seen[j.Kid] || ne != nil || j.E != "AQAB" || len(n) < 256 || len(n) > 1024 {
			return nil, invalid
		}
		seen[j.Kid] = true
		modulus := new(big.Int).SetBytes(n)
		if modulus.BitLen() < 2048 {
			return nil, invalid
		}
		der, err := x509.MarshalPKIXPublicKey(&rsa.PublicKey{N: modulus, E: 65537})
		if err != nil {
			return nil, invalid
		}
		out = append(out, PublicKey{KID: j.Kid, PEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))})
	}
	return out, nil
}
