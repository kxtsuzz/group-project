package authstate

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"strings"
)

var ErrUserCode = errors.New("authstate: invalid user code")
var ErrDeviceExpired = errors.New("authstate: device expired")

type Confirmation struct {
	Status     string `json:"status"`
	ClientName string `json:"client_name,omitempty"`
	Resource   string `json:"resource,omitempty"`
	Scope      string `json:"scope,omitempty"`
}

func validCode(s string) bool {
	if len(s) != 9 || s[4] != '-' {
		return false
	}
	for i, c := range s {
		if i != 4 && !strings.ContainsRune(alphabet, c) {
			return false
		}
	}
	return true
}

var decision = redis.NewScript(`
local digest=redis.call("GET",KEYS[1])
if not digest then return "missing" end
if #digest~=64 or not string.match(digest,"^[0-9a-f]+$") then return "corrupt" end
local k="oauth2_device_code:"..digest
local raw=redis.call("GET",k)
if not raw then redis.call("DEL",KEYS[1]);return "missing" end
local d=cjson.decode(raw)
if d.expires_at<=tonumber(redis.call("TIME")[1]) then redis.call("DEL",k,KEYS[1]);return "expired" end
if d.status=="approved" or d.status=="denied" then return cjson.encode({status="already_"..d.status}) end
if d.status~="pending" then return "corrupt" end
if ARGV[1]=="" then return cjson.encode({status="pending",client_name=d.client_name,resource=d.resource,scope=d.scope}) end
if ARGV[1]=="approve" then d.status="approved";d.user_id=ARGV[2];d.approved_scope=d.scope else d.status="denied" end
redis.call("SET",k,cjson.encode(d),"KEEPTTL");return cjson.encode({status=d.status})
`)

func (s DeviceStore) Confirm(ctx context.Context, code, action, actor string) (Confirmation, error) {
	if !validCode(code) || (action != "" && action != "approve" && action != "deny") || (action != "" && strings.TrimSpace(actor) == "") {
		return Confirmation{}, ErrInvalidDevice
	}
	if s.Redis == nil {
		return Confirmation{}, errors.New("authstate: Redis required")
	}
	raw, e := decision.Run(ctx, s.Redis, []string{"oauth2_device_user_code:" + code}, action, actor).Text()
	if e != nil {
		return Confirmation{}, errors.New("authstate: confirmation storage failed")
	}
	switch raw {
	case "missing":
		return Confirmation{}, ErrUserCode
	case "expired":
		return Confirmation{}, ErrDeviceExpired
	}
	var v Confirmation
	if e = json.Unmarshal([]byte(raw), &v); e != nil {
		return Confirmation{}, errors.New("authstate: invalid state record")
	}
	return v, nil
}
