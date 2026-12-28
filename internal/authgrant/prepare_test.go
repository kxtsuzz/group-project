package authgrant

import (
	"context"
	"errors"
	"kanban/internal/authclients"
	"net/url"
	"testing"
)

type source struct {
	grants []string
	err    error
	calls  int
}

func (s *source) AuthenticateRegistered(context.Context, string, []string) (authclients.Client, error) {
	s.calls++
	return authclients.Client{ID: "fixture", GrantTypes: s.grants}, s.err
}
func TestPrepare(t *testing.T) {
	for _, k := range []Kind{Code, Refresh, Device, Exchange} {
		src := &source{grants: []string{string(k)}}
		g, e := Prepare(context.Background(), url.Values{"grant_type": {string(k)}, "client_id": {"fixture"}}, src)
		if e != nil || g.Kind != k || g.Client.ID != "fixture" || src.calls != 1 {
			t.Fatal("valid branch was not selected")
		}
	}
	for _, x := range []struct {
		body      string
		err, want error
		calls     int
	}{{"", nil, InvalidRequest, 0}, {"grant_type=bad", nil, UnsupportedGrant, 0}, {"grant_type=refresh_token&grant_type=refresh_token", nil, InvalidRequest, 0}, {"grant_type=refresh_token&client_id=", nil, InvalidRequest, 0}, {"grant_type=refresh_token&client_id=x&client_id=y", nil, InvalidRequest, 0}, {"grant_type=refresh_token&client_id=x", authclients.ErrUnexpectedSecret, InvalidRequest, 1}, {"grant_type=refresh_token&client_id=x", authclients.ErrInvalidCredentials, InvalidClient, 1}, {"grant_type=refresh_token&client_id=x", nil, UnauthorizedClient, 1}} {
		p, _ := url.ParseQuery(x.body)
		s := &source{err: x.err}
		g, e := Prepare(context.Background(), p, s)
		if !errors.Is(e, x.want) || g.Kind != "" || s.calls != x.calls {
			t.Fatal("incorrect rejection or ordering")
		}
	}
}
