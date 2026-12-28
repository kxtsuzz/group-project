// Package authstate stores short-lived authorization state in a dedicated standalone Redis.
// A configured database is required; there is no fallback to process memory.
package authstate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"math/big"
	"net/url"
	"strings"
	"time"
)

const DeviceTTL = 5 * time.Minute
const InitialInterval = 5 * time.Second
const alphabet = "23456789BCDFGHJKLMNPQRSTVWXZ"

var ErrInvalidDevice = errors.New("authstate: invalid verified device request")

type DeviceInput struct {
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name"`
	Resource   string `json:"resource"`
	Scope      string `json:"scope"`
	Challenge  string `json:"code_challenge"`
	Method     string `json:"code_challenge_method"`
}
type DeviceCodes struct{ DeviceCode, UserCode string }

func (DeviceCodes) String() string     { return "[redacted device codes]" }
func (c DeviceCodes) GoString() string { return c.String() }

type DeviceStore struct{ Redis *redis.Client }

func valid(in DeviceInput) bool {
	u, e := url.Parse(in.Resource)
	if e != nil || !u.IsAbs() || strings.ContainsAny(in.Resource, "# \t\n\r") || ((u.Scheme == "https" || u.Scheme == "http") && u.Hostname() == "") || strings.TrimSpace(in.ClientID) == "" || in.Method != "S256" {
		return false
	}
	b, e := base64.RawURLEncoding.Strict().DecodeString(in.Challenge)
	if e != nil || len(b) != 32 || base64.RawURLEncoding.EncodeToString(b) != in.Challenge {
		return false
	}
	seen := map[string]bool{}
	for _, s := range strings.Split(in.Scope, " ") {
		if seen[s] {
			return false
		}
		switch s {
		case "core:read:write", "mcp:read:write", "admin:read:write":
		default:
			return false
		}
		seen[s] = true
	}
	return true
}
func newCodes() (DeviceCodes, error) {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return DeviceCodes{}, e
	}
	var u strings.Builder
	for i := 0; i < 8; i++ {
		if i == 4 {
			u.WriteByte('-')
		}
		n, e := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if e != nil {
			return DeviceCodes{}, e
		}
		u.WriteByte(alphabet[n.Int64()])
	}
	return DeviceCodes{base64.RawURLEncoding.EncodeToString(b[:]), u.String()}, nil
}
func deviceDigest(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

var createDevice = redis.NewScript(`
local now=redis.call("TIME")
local endms=now[1]*1000+math.floor(now[2]/1000)+tonumber(ARGV[3])
local data=cjson.decode(ARGV[1])
data.status="pending"; data.created_at=tonumber(now[1]); data.expires_at=math.floor(endms/1000)
data.last_poll_at=cjson.null; data.user_id=cjson.null; data.poll_interval=tonumber(ARGV[4])
if redis.call("MSETNX",KEYS[1],cjson.encode(data),KEYS[2],ARGV[2])==0 then return 0 end
redis.call("PEXPIREAT",KEYS[1],endms);redis.call("PEXPIREAT",KEYS[2],endms);return 1`)

// Start accepts an already authenticated client's authorized grant. It does not authenticate clients.
func (s DeviceStore) Start(ctx context.Context, in DeviceInput) (DeviceCodes, error) {
	if !valid(in) {
		return DeviceCodes{}, ErrInvalidDevice
	}
	if s.Redis == nil {
		return DeviceCodes{}, errors.New("authstate: Redis required")
	}
	b, e := json.Marshal(in)
	if e != nil {
		return DeviceCodes{}, e
	}
	for attempts := 0; attempts < 12; attempts++ {
		if e := ctx.Err(); e != nil {
			return DeviceCodes{}, e
		}
		c, e := newCodes()
		if e != nil {
			return DeviceCodes{}, e
		}
		d := deviceDigest(c.DeviceCode)
		ok, e := createDevice.Run(ctx, s.Redis, []string{"oauth2_device_code:" + d, "oauth2_device_user_code:" + c.UserCode}, b, d, DeviceTTL.Milliseconds(), int(InitialInterval.Seconds())).Int()
		if e != nil {
			return DeviceCodes{}, errors.New("authstate: unable to create device session")
		}
		if ok == 1 {
			return c, nil
		}
	}
	return DeviceCodes{}, errors.New("authstate: code allocation failed")
}
