package main

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"github.com/redis/go-redis/v9"
	"kanban/internal/authsessions"
)

const (
	coreAudience    = "urn:core:internal"
	exchangeGrant   = "urn:ietf:params:oauth:grant-type:token-exchange"
	accessTokenType = "urn:ietf:params:oauth:token-type:access_token"
)

var cacheAuthorization = redis.NewScript(`
if redis.call("EXISTS",KEYS[2])==1 or redis.call("GET",KEYS[1])~=ARGV[1] then return 0 end
redis.call("SET",KEYS[1],ARGV[2],"KEEPTTL")
return 1`)

func (o *webOAuth) forAudience(ctx context.Context, id string, s webSession, target string) (string, error) {
	if target != o.issuer && target != coreAudience {
		return "", authsessions.ErrInvalidInput
	}
	primary := s.Resource
	// Sessions issued before WEB-07 have issuer-bound refresh tokens.
	if primary == "" {
		primary = o.issuer
	}
	if primary == target {
		return s.AccessToken, nil
	}
	if target == o.issuer && s.AuthorizationToken != "" && s.AuthorizationExpiry > time.Now().Unix()+60 {
		return s.AuthorizationToken, nil
	}
	next, err := o.tokens(ctx, url.Values{
		"client_id": {o.id}, "client_secret": {o.secret}, "resource": {target},
		"grant_type": {exchangeGrant}, "subject_token_type": {accessTokenType}, "subject_token": {s.AccessToken},
	})
	if err != nil {
		return "", err
	}
	if next.UserID != s.UserID {
		return "", authsessions.ErrInvalidGrant
	}
	// Only cache an issuer token alongside the same, still-current core session.
	if target == o.issuer {
		key := "session:" + id
		raw, err := o.db.Get(ctx, key).Result()
		if err != nil {
			return "", err
		}
		var current webSession
		if json.Unmarshal([]byte(raw), &current) != nil || current.UserID != s.UserID || current.AccessToken != s.AccessToken || current.Generation != s.Generation {
			return "", redis.Nil
		}
		current.AuthorizationToken = next.AccessToken
		current.AuthorizationExpiry = next.Expires
		updated, err := json.Marshal(current)
		if err != nil {
			return "", err
		}
		n, err := cacheAuthorization.Run(ctx, o.db, []string{key, "refresh:" + id}, raw, updated).Int()
		if err != nil {
			return "", err
		}
		if n != 1 {
			latest, err := o.session(ctx, id)
			if err != nil {
				return "", err
			}
			if latest.UserID != s.UserID || latest.AccessToken != s.AccessToken {
				return "", redis.Nil
			}
		}
	}
	return next.AccessToken, nil
}
