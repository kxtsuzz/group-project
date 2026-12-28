package authstate

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authsessions"
	"strings"
)

// PollInput is passed only after registered-client authentication and grant authorization.
type PollInput struct{ ClientID, DeviceCode, Verifier, Resource string }

// PollError is a protocol outcome. Infrastructure errors are never disguised as a grant.
type PollError string

func (e PollError) Error() string { return string(e) }

const (
	PollInvalidRequest PollError = "invalid_request"
	PollInvalidGrant   PollError = "invalid_grant"
	PollInvalidTarget  PollError = "invalid_target"
	PollPending        PollError = "authorization_pending"
	PollSlow           PollError = "slow_down"
	PollDenied         PollError = "access_denied"
	PollExpired        PollError = "expired_token"
)

func pollChallenge(v string) (string, bool) {
	if len(v) < 43 || len(v) > 128 {
		return "", false
	}
	for _, c := range v {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", c)) {
			return "", false
		}
	}
	h := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(h[:]), true
}

var consumePoll = redis.NewScript(`
local k=KEYS[1];local raw=redis.call("GET",k);if not raw then return "invalid_grant" end
local d=cjson.decode(raw);if d.client_id~=ARGV[1] or d.code_challenge_method~="S256" or d.code_challenge~=ARGV[2] then return "invalid_grant" end
if ARGV[3]=="" then return "invalid_request" end
if d.resource~=ARGV[3] then return "invalid_target" end
local t=redis.call("TIME");local now=tonumber(t[1])+tonumber(t[2])/1000000
if now>=d.expires_at then redis.call("DEL",k);return "expired_token" end
local prior=d.last_poll_at;d.last_poll_at=now
if prior~=nil and prior~=cjson.null and now-prior<d.poll_interval then
 d.poll_interval=d.poll_interval+5;redis.call("SET",k,cjson.encode(d),"KEEPTTL");return "slow_down" end
if d.status=="pending" then redis.call("SET",k,cjson.encode(d),"KEEPTTL");return "authorization_pending" end
if d.status=="denied" then redis.call("DEL",k);return "access_denied" end
if d.status~="approved" or type(d.user_id)~="string" or d.user_id=="" or type(d.scope)~="string" or d.approved_scope~=d.scope then return "corrupt" end
local grant=cjson.encode({client=d.client_id,user=d.user_id,resource=d.resource,scope=d.approved_scope})
redis.call("DEL",k);return grant
`)

// Poll consumes an approved grant once. An expired Redis key is indistinguishable
// from an unknown code. The human-code index retains its original TTL; Confirm
// discards it on lookup if the primary key was consumed.
func (s DeviceStore) Poll(ctx context.Context, in PollInput) (authsessions.Grant, error) {
	var zero authsessions.Grant
	if in.ClientID == "" || in.Verifier == "" || in.DeviceCode == "" {
		return zero, PollInvalidRequest
	}
	ch, ok := pollChallenge(in.Verifier)
	if !ok {
		return zero, PollInvalidGrant
	}
	if s.Redis == nil {
		return zero, errors.New("authstate: Redis required")
	}
	v, e := consumePoll.Run(ctx, s.Redis, []string{"oauth2_device_code:" + deviceDigest(in.DeviceCode)}, in.ClientID, ch, in.Resource).Text()
	if e != nil {
		return zero, errors.New("authstate: poll storage failed")
	}
	switch PollError(v) {
	case PollInvalidRequest, PollInvalidGrant, PollInvalidTarget, PollPending, PollSlow, PollDenied, PollExpired:
		return zero, PollError(v)
	}
	var out struct{ Client, User, Resource, Scope string }
	if json.Unmarshal([]byte(v), &out) != nil {
		return zero, errors.New("authstate: invalid poll record")
	}
	g := authsessions.Grant{ClientID: out.Client, UserID: out.User, Resource: out.Resource, Scopes: strings.Split(out.Scope, " ")}
	if g.Validate() != nil {
		return zero, errors.New("authstate: invalid approved grant")
	}
	return g, nil
}
