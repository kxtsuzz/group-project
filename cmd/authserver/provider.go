package main

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/oauth2"
	"io"
	"kanban/internal/authusers"
	"net/http"
	"os"
	"strings"
)

type provider struct {
	oauth2.Config
	profile string
}

func configuredProviders(issuer string) (map[string]provider, error) {
	out := map[string]provider{}
	for _, name := range []string{"github", "yandex"} {
		prefix := "TASKCLOUD_" + strings.ToUpper(name)
		id, secret := os.Getenv(prefix+"_CLIENT_ID"), os.Getenv(prefix+"_CLIENT_SECRET")
		if id == "" && secret == "" {
			continue
		}
		if id == "" || secret == "" {
			return nil, errors.New("incomplete OAuth credentials for " + name)
		}
		p := provider{Config: oauth2.Config{ClientID: id, ClientSecret: secret, RedirectURL: issuer + "/oauth2/callback/" + name}}
		if issuer == "https://127.0.0.1:9443" && os.Getenv("TASKCLOUD_LOCAL_CALLBACK") == "1" {
			p.RedirectURL = "http://127.0.0.1:8787/oauth2/callback/" + name
		}
		if name == "github" {
			p.Endpoint = oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}
			p.profile = "https://api.github.com/user"
		} else {
			p.Endpoint = oauth2.Endpoint{AuthURL: "https://oauth.yandex.ru/authorize", TokenURL: "https://oauth.yandex.ru/token", AuthStyle: oauth2.AuthStyleInHeader}
			p.profile = "https://login.yandex.ru/info?format=json"
		}
		out[name] = p
	}
	return out, nil
}

func (p provider) identify(ctx context.Context, name, code, verifier string) (authusers.Identity, error) {
	var zero authusers.Identity
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	token, e := p.Exchange(context.WithValue(ctx, oauth2.HTTPClient, client), code, oauth2.VerifierOption(verifier))
	if e != nil {
		return zero, e
	}
	req, e := http.NewRequestWithContext(ctx, "GET", p.profile, nil)
	if e != nil {
		return zero, e
	}
	scheme := "Bearer "
	if name == "yandex" {
		scheme = "OAuth "
	}
	req.Header.Set("Authorization", scheme+token.AccessToken)
	res, e := client.Do(req)
	if e != nil {
		return zero, e
	}
	defer res.Body.Close()
	var profile struct {
		ID       json.Number
		Login    string
		ClientID string `json:"client_id"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&profile) != nil || (name == "yandex" && profile.ClientID != p.ClientID) {
		return zero, errors.New("invalid provider profile")
	}
	id := authusers.Identity{IDP: name, IDPUserID: profile.ID.String(), DisplayName: profile.Login}
	if id.DisplayName == "" {
		id.DisplayName = id.IDPUserID
	}
	return id, id.Validate()
}
