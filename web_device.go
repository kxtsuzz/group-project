package main

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
	"kanban/internal/authstate"
)

const deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

type deviceError string

func (e deviceError) Error() string { return string(e) }

type deviceAttempt struct {
	DeviceCode string `json:"device_code"`
	Verifier   string `json:"code_verifier"`
	Interval   int    `json:"interval"`
	Expires    int64  `json:"expires_at"`
}
type deviceView struct {
	Stage, Code, Message string
	Details              authstate.Confirmation
	English              bool
}

var devicePage = template.Must(template.ParseFiles("device.html"))

func (v deviceView) render(w http.ResponseWriter, r *http.Request, status int) {
	v.English = readCookie(r, "language") == "en"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = devicePage.Execute(w, v)
}

func (o *webOAuth) deviceAPI(ctx context.Context, path string, post url.Values, token string, out any) error {
	method := "GET"
	var body io.Reader
	if post != nil {
		method = "POST"
		body = strings.NewReader(post.Encode())
	}
	req, e := http.NewRequestWithContext(ctx, method, o.issuer+path, body)
	if e != nil {
		return e
	}
	if post != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, e := o.client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode == 400 {
		return deviceError("invalid")
	}
	if res.StatusCode != 200 {
		return errors.New("device service unavailable")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(out)
}

func (a *auth) startDevice(w http.ResponseWriter, r *http.Request) {
	o := a.web
	verifier := oauth2.GenerateVerifier()
	form := url.Values{"client_id": {o.id}, "client_secret": {o.secret}, "scope": {"core:read:write"}, "resource": {coreAudience}, "code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "code_challenge_method": {"S256"}}
	var codes struct {
		Device   string `json:"device_code"`
		User     string `json:"user_code"`
		Interval int    `json:"interval"`
		TTL      int    `json:"expires_in"`
	}
	if o.deviceAPI(r.Context(), "/oauth2/device/authorize", form, "", &codes) != nil || codes.Interval != 5 || codes.TTL != 300 || len(codes.Device) != 43 || len(codes.User) != 9 {
		deviceView{Stage: "error"}.render(w, r, 502)
		return
	}
	data, _ := json.Marshal(deviceAttempt{codes.Device, verifier, codes.Interval, time.Now().Unix() + int64(codes.TTL)})
	id := randomID()
	if !o.db.SetNX(r.Context(), "auth_session:"+id, data, 10*time.Minute).Val() {
		w.WriteHeader(503)
		return
	}
	webCookie(w, "auth_session_id", id, 600)
	deviceView{Stage: "waiting", Code: codes.User}.render(w, r, 200)
}

// Update the polling interval atomically so concurrent tabs cannot bypass it.
var pollWindow = redis.NewScript(`
local raw=redis.call('GET',KEYS[1])
if not raw then return 'missing' end
local s=cjson.decode(raw)
if not s.device_code or not s.code_verifier or not s.interval then return 'invalid' end
local now=tonumber(redis.call('TIME')[1])
if now>=s.expires_at then return 'expired' end
local slow=s.last_poll_at and now-s.last_poll_at<s.interval
s.last_poll_at=now
if slow or ARGV[1]=='slow' then s.interval=s.interval+5 end
local updated=cjson.encode(s)
redis.call('SET',KEYS[1],updated,'KEEPTTL')
if slow then return 'slow_down' end
return updated`)

func (a *auth) webPoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	reply := func(n int, key, value, redirect string) {
		out := map[string]string{key: value}
		if redirect != "" {
			out["redirect"] = redirect
		}
		w.WriteHeader(n)
		_ = json.NewEncoder(w).Encode(out)
	}
	o, ctx := a.web, r.Context()
	id := webID(r, "auth_session_id")
	if id == "" {
		reply(401, "error", "unauthorized", "")
		return
	}
	key := "auth_session:" + id
	raw, e := pollWindow.Run(ctx, o.db, []string{key}, "poll").Text()
	if e != nil {
		reply(503, "error", "server_error", "")
		return
	}
	terminal := func(status, redirect string) {
		o.db.Del(ctx, key)
		webCookie(w, "auth_session_id", "", -1)
		reply(200, "status", status, redirect)
	}
	switch raw {
	case "missing":
		webCookie(w, "auth_session_id", "", -1)
		reply(401, "error", "unauthorized", "")
		return
	case "invalid":
		reply(400, "error", "invalid_request", "")
		return
	case "expired":
		terminal("expired", "/login")
		return
	case "slow_down":
		reply(200, "status", "slow_down", "")
		return
	}
	var d deviceAttempt
	if json.Unmarshal([]byte(raw), &d) != nil {
		reply(500, "error", "server_error", "")
		return
	}
	s, e := o.tokens(ctx, url.Values{"grant_type": {deviceGrant}, "client_id": {o.id}, "client_secret": {o.secret}, "resource": {coreAudience}, "device_code": {d.DeviceCode}, "code_verifier": {d.Verifier}})
	switch e {
	case deviceError("authorization_pending"):
		reply(200, "status", "pending", "")
	case deviceError("slow_down"):
		pollWindow.Run(ctx, o.db, []string{key}, "slow")
		reply(200, "status", "slow_down", "")
	case deviceError("access_denied"):
		terminal("denied", "/login")
	case deviceError("expired_token"), deviceError("invalid_grant"):
		terminal("expired", "/login")
	case nil:
		if !o.saveSession(w, r, s) {
			reply(503, "error", "server_error", "")
			return
		}
		terminal("success", "/home")
	default:
		reply(500, "error", "server_error", "")
	}
}

func (a *auth) deviceForm(w http.ResponseWriter, r *http.Request) {
	o := a.web
	id := webID(r, "session_id")
	s, e := o.session(r.Context(), id)
	if id == "" || e != nil {
		http.Redirect(w, r, "/login", 302)
		return
	}
	input := deviceView{Stage: "input"}
	if r.Method == "GET" {
		input.render(w, r, 200)
		return
	}
	confirm := r.URL.Path == "/login/device/confirm"
	if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		w.WriteHeader(415)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		w.WriteHeader(400)
		return
	}
	code := strings.ToUpper(strings.TrimSpace(r.PostForm.Get("user_code")))
	if len(code) == 8 {
		code = code[:4] + "-" + code[4:]
	}
	if len(r.PostForm["user_code"]) != 1 || len(code) != 9 || code[4] != '-' {
		input.Message = "invalid"
		if confirm {
			input.render(w, r, 400)
		} else {
			input.render(w, r, 200)
		}
		return
	}
	path := "/oauth2/device/confirm"
	var post url.Values
	if confirm {
		action := r.PostForm.Get("action")
		if len(r.PostForm["action"]) != 1 || (action != "approve" && action != "deny") {
			w.WriteHeader(400)
			return
		}
		post = url.Values{"action": {action}, "user_code": {code}}
	} else {
		path += "?user_code=" + url.QueryEscape(code)
	}
	var details authstate.Confirmation
	access, e := o.forAudience(r.Context(), id, s, o.issuer)
	if e == nil {
		e = o.deviceAPI(r.Context(), path, post, access, &details)
	}
	if e == deviceError("invalid") {
		input.Message = "invalid"
		input.render(w, r, 200)
		return
	}
	if e != nil {
		deviceView{Stage: "error"}.render(w, r, 502)
		return
	}
	deviceView{Stage: details.Status, Code: code, Details: details}.render(w, r, 200)
}
