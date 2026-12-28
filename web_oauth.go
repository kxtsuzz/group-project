package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
	"io"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authusers"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type webOAuth struct {
	issuer, id, secret string
	db                 *redis.Client
	client             *http.Client
	user               func(context.Context, string) (*authusers.User, error)
}
type loginAttempt struct{ State, Verifier, Provider string }
type webSession struct {
	Resource            string `json:"resource,omitempty"`
	AuthorizationToken  string `json:"access_token_as,omitempty"`
	AuthorizationExpiry int64  `json:"expires_at_as,omitempty"`
	Generation          string `json:"generation,omitempty"`
	authsessions.Pair
	UserID  string `json:"user_id"`
	Scope   string `json:"scope"`
	Created int64  `json:"created_at"`
	Expires int64  `json:"expires_at"`
}

func configureWebOAuth(db *sql.DB) (*webOAuth, error) {
	raw, set := os.LookupEnv("TASKCLOUD_WEB_REDIS_URL")
	if !set {
		return nil, nil
	}
	opt, e := redis.ParseURL(raw)
	issuer := os.Getenv("TASKCLOUD_RESOURCE_ISSUER")
	id, secret := os.Getenv("TASKCLOUD_WEB_CLIENT_ID"), os.Getenv("TASKCLOUD_WEB_CLIENT_SECRET")
	if e != nil || db == nil || !authsessions.ValidIssuer(issuer) || id == "" || secret == "" {
		return nil, errors.New("invalid web OAuth configuration")
	}
	return &webOAuth{issuer, id, secret, redis.NewClient(opt), &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, (authusers.Store{DB: db}).ByID}, nil
}

func webCookie(w http.ResponseWriter, name, value string, age int) {
	path := "/"
	if name == "auth_session_id" {
		path = "/login"
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: path, MaxAge: age, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}
func webID(r *http.Request, name string) string {
	cookies := r.CookiesNamed(name)
	if len(cookies) != 1 {
		return ""
	}
	s := cookies[0].Value
	b, e := base64.RawURLEncoding.Strict().DecodeString(s)
	if e != nil || len(b) != 32 {
		return ""
	}
	return s
}
func (o *webOAuth) start(w http.ResponseWriter, r *http.Request, provider string) {
	ctx := r.Context()
	id := webID(r, "auth_session_id")
	var attempt loginAttempt
	if id != "" {
		raw, e := o.db.Get(ctx, "auth_session:"+id).Bytes()
		if e != nil && !errors.Is(e, redis.Nil) {
			w.WriteHeader(503)
			return
		}
		if json.Unmarshal(raw, &attempt) != nil || attempt.Provider != provider {
			id = ""
		}
	}
	if id == "" {
		id = randomID()
		attempt = loginAttempt{randomID(), oauth2.GenerateVerifier(), provider}
	}
	raw, _ := json.Marshal(attempt)
	if o.db.Set(ctx, "auth_session:"+id, raw, 10*time.Minute).Err() != nil {
		w.WriteHeader(503)
		return
	}
	q := url.Values{"client_id": {o.id}, "response_type": {"code"}, "redirect_uri": {o.issuer + "/login/callback"}, "scope": {"core:read:write"}, "resource": {coreAudience}, "state": {attempt.State}, "code_challenge": {oauth2.S256ChallengeFromVerifier(attempt.Verifier)}, "code_challenge_method": {"S256"}, "idp_hint": {provider}}
	webCookie(w, "auth_session_id", id, 600)
	http.Redirect(w, r, o.issuer+"/oauth2/authorize?"+q.Encode(), 302)
}

func (o *webOAuth) exchange(ctx context.Context, code, verifier string) (webSession, error) {
	form := url.Values{"code": {code}, "grant_type": {"authorization_code"}, "client_id": {o.id}, "client_secret": {o.secret}, "code_verifier": {verifier}, "redirect_uri": {o.issuer + "/login/callback"}, "resource": {coreAudience}}
	return o.tokens(ctx, form)
}
func (o *webOAuth) tokens(ctx context.Context, form url.Values) (webSession, error) {
	var s webSession
	req, err := http.NewRequestWithContext(ctx, "POST", o.issuer+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return s, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, e := o.client.Do(req)
	if e != nil {
		return s, e
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 {
		return s, errors.New("authorization service unavailable")
	}
	if res.StatusCode != 200 {
		if form.Get("grant_type") == deviceGrant && res.StatusCode == 400 {
			var problem struct{ Error string }
			if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&problem) == nil {
				return s, deviceError(problem.Error)
			}
		}
		return s, authsessions.ErrInvalidGrant
	}
	var token struct {
		authsessions.Pair
		Type   string `json:"token_type"`
		Scope  string `json:"scope"`
		Issued string `json:"issued_token_type"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&token) != nil || token.Type != "Bearer" || token.ExpiresIn != 300 || token.Scope != "core:read:write" {
		return s, authsessions.ErrInvalidInput
	}
	if form.Get("grant_type") == exchangeGrant {
		if token.Issued != accessTokenType || token.RefreshToken != "" {
			return s, authsessions.ErrInvalidInput
		}
	} else if token.RefreshToken == "" {
		return s, authsessions.ErrInvalidInput
	}
	audience := form.Get("resource")
	if audience != coreAudience && audience != o.issuer {
		return s, authsessions.ErrInvalidInput
	}
	keysReq, e := http.NewRequestWithContext(ctx, "GET", o.issuer+"/oauth2/jwks", nil)
	if e != nil {
		return s, e
	}
	resp, e := o.client.Do(keysReq)
	if e != nil {
		return s, e
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if e != nil || resp.StatusCode != 200 {
		return s, authsessions.ErrInvalidInput
	}
	keys, e := authkeys.ParseJWKS(raw)
	if e != nil {
		return s, e
	}
	now := time.Now()
	claims, e := authsessions.VerifyAccess(token.AccessToken, o.issuer, audience, now, keys)
	if e != nil || claims.ExpiresAt <= now.Unix()+60 || claims.Subject == "" || claims.ClientID != o.id || claims.Scope != token.Scope {
		return s, authsessions.ErrInvalidInput
	}
	return webSession{Resource: audience, Pair: token.Pair, UserID: claims.Subject, Scope: token.Scope, Created: now.Unix(), Expires: claims.ExpiresAt}, nil
}

func (a *auth) webCallback(w http.ResponseWriter, r *http.Request) {
	o := a.web
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	webCookie(w, "auth_session_id", "", -1)
	fail := func(status int, msg string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		io.WriteString(w, `<!doctype html><html lang="ru"><meta charset="utf-8"><title>TaskCloud</title><p>`+msg+`</p><a href="/login">Вернуться к входу</a></html>`)
	}
	id := webID(r, "auth_session_id")
	var attempt loginAttempt
	if id == "" {
		fail(400, "Сессия входа не найдена.")
		return
	}
	raw, e := o.db.GetDel(ctx, "auth_session:"+id).Bytes()
	if e != nil && !errors.Is(e, redis.Nil) {
		fail(503, "Хранилище недоступно.")
		return
	}
	if json.Unmarshal(raw, &attempt) != nil {
		fail(400, "Сессия входа истекла.")
		return
	}
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || len(q["state"]) != 1 || q.Get("state") == "" || q.Get("state") != attempt.State {
		fail(200, "Не удалось подтвердить запрос входа.")
		return
	}
	if q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
		fail(200, "Вход не завершён.")
		return
	}
	s, e := o.exchange(ctx, q.Get("code"), attempt.Verifier)
	if errors.Is(e, authsessions.ErrInvalidGrant) {
		fail(200, "Сервер отклонил код входа.")
		return
	}
	if e != nil {
		fail(500, "Не удалось проверить токен.")
		return
	}
	user, e := o.user(ctx, s.UserID)
	if e != nil || user == nil || !user.Active || user.ID != s.UserID || user.IDP != attempt.Provider || user.IDPUserID == "" {
		fail(403, "Доступ закрыт.")
		return
	}
	if !o.saveSession(w, r, s) {
		fail(503, "Не удалось сохранить сессию.")
		return
	}
	http.Redirect(w, r, "/home", 302)
}

func (o *webOAuth) saveSession(w http.ResponseWriter, r *http.Request, s webSession) bool {
	ctx := r.Context()
	version, err := o.db.Get(ctx, "generation:"+s.UserID).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return false
	}
	s.Generation = version
	sid := randomID()
	encoded, _ := json.Marshal(s)
	if !o.db.SetNX(ctx, "session:"+sid, encoded, authsessions.RefreshTTL).Val() {
		return false
	}
	if old := webID(r, "session_id"); old != "" {
		o.db.Del(ctx, "session:"+old)
	}
	webCookie(w, "session_id", sid, 0)
	return true
}
