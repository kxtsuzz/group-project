package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authclients"
	"kanban/internal/authgrant"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authstate"
	"kanban/internal/authusers"
)

type deviceFixture struct{}

func (deviceFixture) AuthenticateRegistered(_ context.Context, id string, secrets []string) (authclients.Client, error) {
	if id != "web" || len(secrets) != 1 || secrets[0] != "secret" {
		return authclients.Client{}, authclients.ErrInvalidCredentials
	}
	return authclients.Client{ID: id, Name: "TaskCloud Web", GrantTypes: []string{deviceGrant}, AllowedScopes: []string{"core:read:write"}}, nil
}
func (deviceFixture) ByID(_ context.Context, id string) (*authusers.User, error) {
	return &authusers.User{ID: id, Active: true}, nil
}
func (deviceFixture) CreatePair(ctx context.Context, g authsessions.Grant, s authsessions.AccessSigner) (authsessions.Session, authsessions.Pair, error) {
	token, e := s.Sign(ctx, g, time.Now())
	return authsessions.Session{}, authsessions.Pair{AccessToken: token, RefreshToken: "refresh", ExpiresIn: 300}, e
}

func TestWebDevice(t *testing.T) {
	opt := &redis.Options{}
	if raw := os.Getenv("TASKCLOUD_DEVICE_TEST_URL"); raw != "" {
		var err error
		opt, err = redis.ParseURL(raw)
		if err != nil {
			t.Fatal("bad test redis address")
		}
	} else {
		t.Skip("Set TASKCLOUD_DEVICE_TEST_URL to a dedicated Redis database for the device scripts")
	}
	rs := redis.NewClient(opt)
	defer rs.Close()
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	private := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	public := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&key.PublicKey)}))
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	signer := authsessions.JWTSigner{Issuer: srv.URL, Active: func(context.Context) (authkeys.SigningKey, error) {
		return authkeys.SigningKey{KID: "web", Algorithm: "RS256", PrivatePEM: private, IsActive: true}, nil
	}}
	fixture := deviceFixture{}
	keys := testWebKeys{{KID: "web", PEM: public}}
	store := authstate.DeviceStore{Redis: rs}
	mux.Handle("/oauth2/jwks", authkeys.NewJWKSHandler(keys))
	mux.Handle("/oauth2/device/authorize", authstate.NewDeviceAuthorization(srv.URL, fixture, store))
	mux.Handle("/oauth2/device/confirm", authstate.NewConfirmHandler(srv.URL, keys, fixture, store))
	mux.Handle("/oauth2/token", authgrant.NewDeviceGrantHandler(fixture, store, fixture, signer))
	o := &webOAuth{srv.URL, "web", "secret", rs, srv.Client(), fixture.ByID}
	a := &auth{web: o}
	actor := randomID()
	token, err := signer.Sign(t.Context(), authsessions.Grant{UserID: actor, ClientID: "web", Resource: srv.URL, Scopes: []string{"core:read:write"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	if !o.saveSession(w, httptest.NewRequest("GET", "/", nil), webSession{UserID: actor, Expires: time.Now().Unix() + 300, Pair: authsessions.Pair{AccessToken: token, RefreshToken: "refresh"}}) {
		t.Fatal("session")
	}
	cookie := w.Result().Cookies()[0]
	rs.Expire(t.Context(), "session:"+cookie.Value, time.Minute)
	for _, action := range []string{"approve", "deny", "pending", "expired"} {
		t.Run(action, func(t *testing.T) {
			w := httptest.NewRecorder()
			a.showLogin(w, httptest.NewRequest("GET", "/login?type=code", nil))
			code := regexp.MustCompile(`[23456789BCDFGHJKLMNPQRSTVWXZ]{4}-[23456789BCDFGHJKLMNPQRSTVWXZ]{4}`).FindString(w.Body.String())
			if w.Code != 200 || code == "" {
				t.Fatalf("device start %d", w.Code)
			}
			pre := w.Result().Cookies()[0]
			poll := func(want string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("GET", "/login/code/poll", nil)
				r.AddCookie(pre)
				p := httptest.NewRecorder()
				a.webPoll(p, r)
				if !strings.Contains(p.Body.String(), want) {
					t.Fatalf("want %s got %s", want, p.Body.String())
				}
				return p
			}
			if action == "pending" {
				poll("pending")
				poll("slow_down")
				return
			}
			if action == "expired" {
				rs.Eval(t.Context(), `local s=cjson.decode(redis.call('GET',KEYS[1]));s.expires_at=1;return redis.call('SET',KEYS[1],cjson.encode(s),'EX',60)`, []string{"auth_session:" + pre.Value})
				poll("expired")
				return
			}
			post := func(path string, data url.Values) *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", path, strings.NewReader(data.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.AddCookie(cookie)
				rec := httptest.NewRecorder()
				a.deviceForm(rec, r)
				if rec.Code != 200 {
					t.Fatal("status", rec.Code)
				}
				return rec
			}
			data := url.Values{"user_code": {code}}
			if !strings.Contains(post("/login/device", data).Body.String(), "TaskCloud Web") {
				t.Fatal("no review")
			}
			data.Set("action", action)
			post("/login/device/confirm", data)
			if action == "deny" {
				poll("denied")
			} else {
				p := poll("success")
				var id string
				for _, c := range p.Result().Cookies() {
					if c.Name == "session_id" {
						id = c.Value
					}
				}
				s, e := o.session(t.Context(), id)
				if e != nil || s.UserID != actor {
					t.Fatal("wrong account")
				}
				rs.Expire(t.Context(), "session:"+id, time.Minute)
			}
			poll("unauthorized")
		})
	}
}

func TestDevicePages(t *testing.T) {
	rs := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer rs.Close()
	a := &auth{web: &webOAuth{db: rs}}
	w := httptest.NewRecorder()
	a.webPoll(w, httptest.NewRequest("GET", "/login/code/poll", nil))
	if w.Code != 401 || !strings.Contains(w.Body.String(), "unauthorized") {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	a.deviceForm(w, httptest.NewRequest("GET", "/login/device", nil))
	if w.Code != 302 || w.Header().Get("Location") != "/login" {
		t.Fatal("anonymous approval")
	}
	for _, lang := range []string{"ru", "en"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: "language", Value: lang})
		for _, stage := range []string{"waiting", "pending", "input", "approved", "denied", "error"} {
			w = httptest.NewRecorder()
			deviceView{Stage: stage, Code: "B234-C567"}.render(w, r, 200)
			if !strings.Contains(w.Body.String(), "</html>") || !strings.Contains(w.Body.String(), `lang="`+lang+`"`) {
				t.Fatal(stage)
			}
		}
	}
}
