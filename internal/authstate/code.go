package authstate

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authrequest"
	"kanban/internal/authusers"
	"time"
)

type CodeStore struct{ Redis *redis.Client }
type Authorization struct {
	Request  authrequest.Request
	Identity authusers.Identity
}

func (s CodeStore) Issue(ctx context.Context, a Authorization) (string, error) {
	if a.Identity.Validate() != nil || a.Request.Provider != a.Identity.IDP || a.Request.ClientID == "" || a.Request.ChallengeMethod != "S256" {
		return "", PollInvalidRequest
	}
	var b [32]byte
	rand.Read(b[:])
	code := base64.RawURLEncoding.EncodeToString(b[:])
	raw, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	ok, err := s.Redis.SetNX(ctx, "oauth2_authorization_code:"+deviceDigest(a.Request.ClientID+code), raw, 5*time.Minute).Result()
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("authorization code collision")
	}
	return code, nil
}

// Only the request that consumes the exact validated record can issue tokens.
var consumeCode = redis.NewScript(`if redis.call("GET",KEYS[1])==ARGV[1] then return redis.call("DEL",KEYS[1]) end return 0`)

func (s CodeStore) Redeem(ctx context.Context, id, code, redirect, verifier, resource string) (Authorization, error) {
	var zero, a Authorization
	if code == "" || id == "" {
		return zero, PollInvalidRequest
	}
	key := "oauth2_authorization_code:" + deviceDigest(id+code)
	raw, err := s.Redis.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return zero, PollInvalidGrant
	}
	if err != nil {
		return zero, err
	}
	if err = json.Unmarshal([]byte(raw), &a); err != nil {
		return zero, err
	}
	r := a.Request
	if redirect == "" {
		return zero, PollInvalidRequest
	}
	if r.ClientID != id || r.RedirectURI != redirect {
		return zero, PollInvalidGrant
	}
	if verifier == "" {
		return zero, PollInvalidRequest
	}
	challenge, ok := pollChallenge(verifier)
	if !ok || r.ChallengeMethod != "S256" || r.Challenge != challenge {
		return zero, PollInvalidGrant
	}
	if resource == "" {
		return zero, PollInvalidRequest
	}
	if resource != r.Resource {
		return zero, PollInvalidTarget
	}
	n, err := consumeCode.Run(ctx, s.Redis, []string{key}, raw).Int()
	if err != nil {
		return zero, err
	}
	if n != 1 {
		return zero, PollInvalidGrant
	}
	return a, nil
}
