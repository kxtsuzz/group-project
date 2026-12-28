package authstate

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPollChallengeContract(t *testing.T) {
	got, ok := pollChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
	if !ok || got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatal("RFC7636 example did not match")
	}
	for _, s := range []string{"", strings.Repeat("a", 42), strings.Repeat("b", 129), strings.Repeat("!", 43)} {
		if _, ok := pollChallenge(s); ok {
			t.Fatal("invalid verifier accepted")
		}
	}
	if _, e := (DeviceStore{}).Poll(context.Background(), PollInput{}); !errors.Is(e, PollInvalidRequest) {
		t.Fatal("empty request")
	}
}
func TestPollDisposableRedis(t *testing.T) {
	u := os.Getenv("TASKCLOUD_TEST_DISPOSABLE_REDIS_URL")
	if u == "" {
		t.Skip("requires explicit disposable loopback Redis")
	}
	o, e := redis.ParseURL(u)
	if e != nil {
		t.Fatal("invalid disposable address")
	}
	h, _, e := net.SplitHostPort(o.Addr)
	if e != nil || !net.ParseIP(h).IsLoopback() {
		t.Fatal("loopback only")
	}
	r := redis.NewClient(o)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	s := DeviceStore{r}
	v := strings.Repeat("a", 43)
	makeSession := func() (DeviceCodes, PollInput) {
		t.Helper()
		i := specimen()
		i.Challenge, _ = pollChallenge(v)
		c, e := s.Start(ctx, i)
		if e != nil {
			t.Fatal("creation failed")
		}
		return c, PollInput{i.ClientID, c.DeviceCode, v, i.Resource}
	}
	_, p := makeSession()
	expect := func(x PollInput, want PollError) {
		t.Helper()
		if _, e := s.Poll(ctx, x); !errors.Is(e, want) {
			t.Fatal("unexpected poll outcome; expected " + want)
		}
	}
	x := p
	x.ClientID += "x"
	expect(x, PollInvalidGrant)
	x = p
	x.Verifier = strings.Repeat("b", 43)
	expect(x, PollInvalidGrant)
	x = p
	x.Resource += "/x"
	expect(x, PollInvalidTarget)
	expect(p, PollPending)
	expect(p, PollSlow)
	c, p := makeSession()
	if _, e := s.Confirm(ctx, c.UserCode, "deny", "fixture"); e != nil {
		t.Fatal("deny failed")
	}
	expect(p, PollDenied)
	expect(p, PollInvalidGrant)
	c, p = makeSession()
	if _, e := s.Confirm(ctx, c.UserCode, "approve", "fixture"); e != nil {
		t.Fatal("approve failed")
	}
	res := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			g, e := s.Poll(ctx, p)
			if e == nil && (g.UserID != "fixture" || g.ClientID != p.ClientID || g.Resource != p.Resource) {
				e = errors.New("invalid returned grant")
			}
			res <- e
		}()
	}
	a, b := <-res, <-res
	if !((a == nil && errors.Is(b, PollInvalidGrant)) || (b == nil && errors.Is(a, PollInvalidGrant))) {
		t.Fatal("approved grant did not have exactly one consumer")
	}
}
