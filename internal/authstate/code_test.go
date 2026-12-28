package authstate

import (
	"context"
	"errors"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authrequest"
	"kanban/internal/authusers"
	"strings"
	"testing"
	"time"
)

func TestOneTimeCode(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	store := CodeStore{client}
	ctx := context.Background()
	verifier := strings.Repeat("x", 43)
	ch, _ := pollChallenge(verifier)
	a := Authorization{authrequest.Request{ClientID: "app", RedirectURI: "https://site.test/cb", Provider: "github", Challenge: ch, ChallengeMethod: "S256", Resource: "urn:core:internal"}, authusers.Identity{IDP: "github", IDPUserID: "42"}}
	issue := func() string {
		code, e := store.Issue(ctx, a)
		if e != nil || len(code) != 43 {
			t.Fatal(e)
		}
		return code
	}
	code := issue()
	r := a.Request
	for _, tc := range []struct {
		id, url, v, res string
		want            error
	}{
		{"other", r.RedirectURI, verifier, r.Resource, PollInvalidGrant},
		{"app", r.RedirectURI + "/", verifier, r.Resource, PollInvalidGrant},
		{"app", r.RedirectURI, strings.Repeat("z", 43), r.Resource, PollInvalidGrant},
		{"app", r.RedirectURI, verifier, "other", PollInvalidTarget},
		{"app", r.RedirectURI, verifier, "", PollInvalidRequest},
	} {
		if _, e := store.Redeem(ctx, tc.id, code, tc.url, tc.v, tc.res); !errors.Is(e, tc.want) {
			t.Fatalf("got %v want %v", e, tc.want)
		}
	}
	redeem := func(c string) error {
		_, e := store.Redeem(ctx, "app", c, r.RedirectURI, verifier, r.Resource)
		return e
	}
	results := make(chan error, 8)
	for range 8 {
		go func() { results <- redeem(code) }()
	}
	wins := 0
	for range 8 {
		if e := <-results; e == nil {
			wins++
		} else if !errors.Is(e, PollInvalidGrant) {
			t.Fatal(e)
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
	expired := issue()
	server.FastForward(5 * time.Minute)
	if !errors.Is(redeem(expired), PollInvalidGrant) {
		t.Fatal("expired code accepted")
	}
}
