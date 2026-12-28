package authsessions

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"kanban/internal/authkeys"
)

var errAccessToken = errors.New("authsessions: invalid access token")

const AccessTTL = 5 * time.Minute

type JWTSigner struct {
	Issuer string
	Active func(context.Context) (authkeys.SigningKey, error)
}
type AccessClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	ClientID  string `json:"client_id"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	JTI       string `json:"jti"`
	Scope     string `json:"scope"`
}

func (c AccessClaims) GetIssuer() (string, error)  { return c.Issuer, nil }
func (c AccessClaims) GetSubject() (string, error) { return c.Subject, nil }
func (c AccessClaims) GetAudience() (jwt.ClaimStrings, error) {
	return jwt.ClaimStrings{c.Audience}, nil
}
func (c AccessClaims) GetIssuedAt() (*jwt.NumericDate, error) {
	return jwt.NewNumericDate(time.Unix(c.IssuedAt, 0)), nil
}
func (c AccessClaims) GetExpirationTime() (*jwt.NumericDate, error) {
	return jwt.NewNumericDate(time.Unix(c.ExpiresAt, 0)), nil
}
func (c AccessClaims) GetNotBefore() (*jwt.NumericDate, error) { return nil, nil }

// ValidIssuer reports whether v is a configured HTTPS origin.
func ValidIssuer(v string) bool { return validIssuer(v) }

func validIssuer(v string) bool {
	u, e := url.Parse(v)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "" && v == "https://"+u.Host && !strings.ContainsAny(v, "?#")
}
func (s JWTSigner) Sign(ctx context.Context, g Grant, now time.Time) (string, error) {
	if !validIssuer(s.Issuer) || s.Active == nil || now.Unix() <= 0 {
		return "", ErrInvalidInput
	}
	if err := g.Validate(); err != nil {
		return "", err
	}
	k, e := s.Active(ctx)
	if e != nil {
		return "", e
	}
	if k.KID == "" || !k.IsActive || k.Algorithm != "RS256" {
		return "", errAccessToken
	}
	pk, e := jwt.ParseRSAPrivateKeyFromPEM([]byte(k.PrivatePEM))
	if e != nil || pk.N.BitLen() < 2048 {
		return "", errAccessToken
	}
	var id [16]byte
	if _, e = rand.Read(id[:]); e != nil {
		return "", e
	}
	c := AccessClaims{Issuer: s.Issuer, Subject: g.UserID, Audience: g.Resource, ClientID: g.ClientID, IssuedAt: now.Unix(), ExpiresAt: now.Add(AccessTTL).Unix(), JTI: base64.RawURLEncoding.EncodeToString(id[:]), Scope: strings.Join(g.Scopes, " ")}
	t := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	t.Header["kid"] = k.KID
	return t.SignedString(pk)
}

// SignInTx reads the signing key on the caller's transaction, without borrowing
// another connection or allowing concurrent rotation of the selected row.
func (s JWTSigner) SignInTx(ctx context.Context, tx *sql.Tx, g Grant, now time.Time) (string, error) {
	s.Active = func(ctx context.Context) (authkeys.SigningKey, error) { return authkeys.ActiveInTx(ctx, tx) }
	return s.Sign(ctx, g, now)
}

// ErrWrongAudience identifies an otherwise verified token for a different resource.
var ErrWrongAudience = errors.New("authsessions: token issued for another audience")

func VerifyAccess(raw, issuer, audience string, now time.Time, keys []authkeys.PublicKey) (AccessClaims, error) {
	if !validIssuer(issuer) || audience == "" {
		return AccessClaims{}, ErrInvalidInput
	}
	var c AccessClaims
	t, e := jwt.ParseWithClaims(raw, &c, func(t *jwt.Token) (any, error) {
		kid, ok := t.Header["kid"].(string)
		if !ok || kid == "" || t.Header["typ"] != "JWT" || t.Method != jwt.SigningMethodRS256 {
			return nil, errAccessToken
		}
		for _, k := range keys {
			if k.KID == kid {
				pub, e := jwt.ParseRSAPublicKeyFromPEM([]byte(k.PEM))
				if e != nil || pub.N.BitLen() < 2048 {
					return nil, errAccessToken
				}
				return pub, nil
			}
		}
		return nil, errAccessToken
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithStrictDecoding(), jwt.WithIssuer(issuer), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(func() time.Time { return now }))
	if e != nil || !t.Valid || c.IssuedAt <= 0 || c.ExpiresAt-c.IssuedAt != 300 {
		return AccessClaims{}, errAccessToken
	}
	j, e := base64.RawURLEncoding.Strict().DecodeString(c.JTI)
	if e != nil || len(j) != 16 || base64.RawURLEncoding.EncodeToString(j) != c.JTI {
		return AccessClaims{}, errAccessToken
	}
	g := Grant{ClientID: c.ClientID, UserID: c.Subject, Resource: c.Audience, Scopes: strings.Split(c.Scope, " ")}
	if g.Validate() != nil {
		return AccessClaims{}, errAccessToken
	}
	if c.Audience != audience {
		return AccessClaims{}, ErrWrongAudience
	}
	return c, nil
}
