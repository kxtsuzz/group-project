package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

type testWebKeys []authkeys.PublicKey

func (k testWebKeys) PublicKeys(context.Context) ([]authkeys.PublicKey, error) { return k, nil }

func TestWebOAuth(t *testing.T) {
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
	mux.Handle("/oauth2/jwks", authkeys.NewJWKSHandler(testWebKeys{{KID: "web", PEM: public}}))
	var rotations, exchanges atomic.Int32
	mux.HandleFunc("/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("grant_type") == exchangeGrant {
			exchanges.Add(1)
			if r.PostFormValue("subject_token") == "" || r.PostFormValue("subject_token_type") != accessTokenType || r.PostFormValue("resource") != srv.URL || r.PostFormValue("client_secret") != "secret" {
				t.Error("wrong exchange form")
			}
			issued := time.Now()
			if r.PostFormValue("subject_token") == "near-expiry" {
				issued = issued.Add(-250 * time.Second)
			}
			aud := srv.URL
			if r.PostFormValue("subject_token") == "wrong-audience" {
				aud = coreAudience
			}
			access, err := signer.Sign(r.Context(), authsessions.Grant{UserID: "user", ClientID: "web", Resource: aud, Scopes: []string{"core:read:write"}}, issued)
			if err != nil {
				t.Error(err)
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": access, "issued_token_type": accessTokenType, "expires_in": 300, "token_type": "Bearer", "scope": "core:read:write"})
			return
		}
		if r.PostFormValue("client_secret") != "secret" || r.PostFormValue("client_id") != "web" || r.PostFormValue("resource") != coreAudience {
			t.Error("wrong client or resource")
		}
		code := r.PostFormValue("code")
		if r.PostFormValue("grant_type") == "refresh_token" {
			rotations.Add(1)
			if r.PostFormValue("refresh_token") != "refresh" {
				t.Error("missing refresh token")
			}
		} else if oauth2.S256ChallengeFromVerifier(r.PostFormValue("code_verifier")) != code && code != "invalid" {
			t.Error("wrong verifier")
		}
		access, err := signer.Sign(r.Context(), authsessions.Grant{UserID: "user", ClientID: "web", Resource: coreAudience, Scopes: []string{"core:read:write"}}, time.Now())
		if err != nil {
			t.Error(err)
		}
		if code == "invalid" {
			access += "x"
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": access, "expires_in": 300, "token_type": "Bearer", "refresh_token": "refresh", "scope": "core:read:write"})
	})
	for _, provider := range []string{"github", "yandex"} {
		t.Run(provider, func(t *testing.T) {
			server := miniredis.RunT(t)
			rs := redis.NewClient(&redis.Options{Addr: server.Addr()})
			defer rs.Close()
			o := &webOAuth{srv.URL, "web", "secret", rs, srv.Client(), func(context.Context, string) (*authusers.User, error) {
				return &authusers.User{ID: "user", IDP: provider, IDPUserID: "123", Active: true}, nil
			}}
			uid := legacyWorkspaceID(provider, "123")
			space := &Workspace{account: "Existing", dir: "data/users/" + uid + "/", boards: []*Board{{}}}
			a := &auth{web: o, sessions: map[string]session{}, spaces: map[string]*Workspace{uid: space}}
			start := func(previous *http.Cookie) (*http.Cookie, url.Values) {
				r := httptest.NewRequest("GET", "/login?type="+provider, nil)
				if previous != nil {
					r.AddCookie(previous)
				}
				w := httptest.NewRecorder()
				a.showLogin(w, r)
				loc, e := w.Result().Location()
				if e != nil || loc.Scheme+"://"+loc.Host != srv.URL || loc.Path != "/oauth2/authorize" || loc.Query().Get("resource") != coreAudience || loc.Query().Get("idp_hint") != provider || loc.Query().Get("redirect_uri") != srv.URL+"/login/callback" || loc.Query().Has("client_secret") {
					t.Fatal("wrong authorization redirect")
				}
				c := w.Result().Cookies()[0]
				if !c.HttpOnly || !c.Secure || c.Path != "/login" || c.SameSite != http.SameSiteLaxMode {
					t.Fatal("cookie attributes")
				}
				return c, loc.Query()
			}
			finish := func(c *http.Cookie, state, code string, status int) *http.Response {
				r := httptest.NewRequest("GET", "/login/callback?state="+state+"&code="+code, nil)
				r.AddCookie(c)
				w := httptest.NewRecorder()
				a.webCallback(w, r)
				if w.Code != status {
					t.Fatalf("status %d expected %d", w.Code, status)
				}
				return w.Result()
			}
			c, q := start(nil)
			server.FastForward(9 * time.Minute)
			c2, q2 := start(c)
			if c.Value != c2.Value || q.Get("state") != q2.Get("state") || server.TTL("auth_session:"+c.Value) != 10*time.Minute {
				t.Fatal("resume login")
			}
			finish(c, "other", "invalid", 200)
			finish(c, q.Get("state"), "invalid", 400)
			c, q = start(nil)
			finish(c, q.Get("state"), "invalid", 500)
			c, q = start(nil)
			server.FastForward(11 * time.Minute)
			finish(c, q.Get("state"), "invalid", 400)
			c, q = start(nil)
			res := finish(c, q.Get("state"), q.Get("code_challenge"), 302)
			if res.Header.Get("Location") != "/home" {
				t.Fatal("home")
			}
			finish(c, q.Get("state"), q.Get("code_challenge"), 400)
			var sid *http.Cookie
			for _, v := range res.Cookies() {
				if v.Name == "session_id" {
					sid = v
				}
			}
			if sid == nil || !sid.Secure || !sid.HttpOnly || sid.Path != "/" || len(sid.Value) != 43 {
				t.Fatal("session cookie")
			}
			r := httptest.NewRequest("GET", "/home", nil)
			r.AddCookie(sid)
			w := httptest.NewRecorder()
			if !a.webRequest(w, r) {
				t.Fatal("restore session")
			}
			a.home(w, r)
			if w.Header().Get("Location") != "/projects/"+uid+"-0" {
				t.Fatal("wrong board")
			}
			var s webSession
			raw, _ := server.Get("session:" + sid.Value)
			if json.Unmarshal([]byte(raw), &s) != nil || s.UserID != "user" || s.RefreshToken != "refresh" {
				t.Fatal("session not persisted")
			}
			bad := s
			bad.AccessToken = "wrong-audience"
			if _, err := o.forAudience(t.Context(), sid.Value, bad, srv.URL); err != authsessions.ErrInvalidInput {
				t.Fatal("wrong audience accepted", err)
			}
			bad.AccessToken = "near-expiry"
			if _, err := o.forAudience(t.Context(), sid.Value, bad, srv.URL); err != authsessions.ErrInvalidInput {
				t.Fatal("short-lived token accepted", err)
			}
			exchanges.Store(0)
			for range 2 {
				as, err := o.forAudience(t.Context(), sid.Value, s, srv.URL)
				if err != nil || as == "" || as == s.AccessToken {
					t.Fatal("exchange failed", err)
				}
				s, err = o.session(t.Context(), sid.Value)
				if err != nil || s.AuthorizationToken != as {
					t.Fatal("exchange cache failed")
				}
			}
			if exchanges.Load() != 1 {
				t.Fatal("expected one exchange")
			}
			s.Expires = time.Now().Unix() + 50
			b, _ := json.Marshal(s)
			server.Set("session:"+sid.Value, string(b))
			rotations.Store(0)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			results := make(chan bool, 4)
			for range 4 {
				go func() {
					refreshed, err := o.session(ctx, sid.Value)
					results <- err == nil && refreshed.AuthorizationToken == "" && refreshed.Expires > time.Now().Unix()+60
				}()
			}
			for range 4 {
				if !<-results {
					t.Fatal("refresh failed")
				}
			}
			if rotations.Load() != 1 {
				t.Fatal("refresh token reused")
			}
			logout := httptest.NewRequest("POST", "/logout", nil)
			logout.AddCookie(sid)
			a.logout(httptest.NewRecorder(), logout)
			if server.Exists("session:"+sid.Value) || a.webRequest(httptest.NewRecorder(), r) {
				t.Fatal("logged out session accepted")
			}
		})
	}
}
