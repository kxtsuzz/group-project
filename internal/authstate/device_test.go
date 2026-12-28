package authstate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"net"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func specimen() DeviceInput {
	return DeviceInput{"test-client", "Test", "https://resource.example", "core:read:write", base64.RawURLEncoding.EncodeToString(make([]byte, 32)), "S256"}
}
func TestDeviceContract(t *testing.T) {
	in := specimen()
	if !valid(in) {
		t.Fatal("valid fixture rejected")
	}
	for _, f := range []func(*DeviceInput){func(x *DeviceInput) { x.ClientID = "" }, func(x *DeviceInput) { x.Scope = "core:read:write core:read:write" }, func(x *DeviceInput) { x.Resource = "/relative" }, func(x *DeviceInput) { x.Challenge = "bad" }, func(x *DeviceInput) { x.Method = "plain" }} {
		x := in
		f(&x)
		if _, e := (DeviceStore{}).Start(context.Background(), x); !errors.Is(e, ErrInvalidDevice) {
			t.Fatal("expected invalid input")
		}
	}
	if _, e := (DeviceStore{}).Start(context.Background(), in); e == nil {
		t.Fatal("Redis must be explicit")
	}
	re := regexp.MustCompile("^[" + alphabet + "]{4}-[" + alphabet + "]{4}$")
	for i := 0; i < 64; i++ {
		c, e := newCodes()
		b, err := base64.RawURLEncoding.Strict().DecodeString(c.DeviceCode)
		if e != nil || err != nil || len(b) != 32 || !re.MatchString(c.UserCode) {
			t.Fatal("code format")
		}
	}
}
func TestDeviceRedis(t *testing.T) {
	u := os.Getenv("TASKCLOUD_TEST_DISPOSABLE_REDIS_URL")
	if u == "" {
		t.Skip("requires explicit disposable standalone loopback Redis")
	}
	o, e := redis.ParseURL(u)
	if e != nil {
		t.Fatal("invalid disposable Redis URL")
	}
	host, _, e := net.SplitHostPort(o.Addr)
	if e != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("test requires numeric loopback")
	}
	r := redis.NewClient(o)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, e := (DeviceStore{r}).Start(ctx, specimen())
	if e != nil {
		t.Fatal("device creation failed")
	}
	d := deviceDigest(c.DeviceCode)
	k := "oauth2_device_code:" + d
	index := "oauth2_device_user_code:" + c.UserCode
	raw, e := r.Get(ctx, k).Result()
	var data map[string]any
	if e != nil || json.Unmarshal([]byte(raw), &data) != nil || data["status"] != "pending" || data["poll_interval"] != float64(5) || data["expires_at"].(float64)-data["created_at"].(float64) != 300 || strings.Contains(raw, c.DeviceCode) {
		t.Fatal("invalid device state")
	}
	if got, e := r.Get(ctx, index).Result(); e != nil || got != d {
		t.Fatal("index mismatch")
	}
	for _, key := range []string{k, index} {
		ttl, e := r.PTTL(ctx, key).Result()
		if e != nil || ttl <= 290*time.Second || ttl > DeviceTTL {
			t.Fatal("incorrect Redis TTL")
		}
	}
	spare := "oauth2_device_code:test-only-" + d
	v, e := createDevice.Run(ctx, r, []string{spare, index}, "{}", d, DeviceTTL.Milliseconds(), 5).Int()
	if e != nil || v != 0 || r.Exists(ctx, spare).Val() != 0 {
		t.Fatal("index collision was not atomic")
	}
}
