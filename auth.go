package main

import (
	"context"
	"crypto/rand"

	"encoding/base64"
	"encoding/json"

	"golang.org/x/oauth2"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"

	"strings"
	"sync"
	"time"
)

type pendingLogin struct {
	provider, state, verifier string
	expires                   time.Time
}
type session struct {
	space   *Workspace
	expires time.Time
}
type auth struct {
	web      *webOAuth
	teams    map[string]team
	mu       sync.Mutex
	pending  map[string]pendingLogin
	sessions map[string]session
	spaces   map[string]*Workspace
	login    *template.Template
}
type credentials struct{ ClientID, ClientSecret string }

func providerConfig(name string) *oauth2.Config {
	var endpoint oauth2.Endpoint
	switch name {
	case "github":
		endpoint = oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}
	case "yandex":
		endpoint = oauth2.Endpoint{AuthURL: "https://oauth.yandex.ru/authorize", TokenURL: "https://oauth.yandex.ru/token", AuthStyle: oauth2.AuthStyleInHeader}
	default:
		return nil
	}
	var c credentials
	raw, err := os.ReadFile("data/" + name + ".json")
	if err != nil || json.Unmarshal(raw, &c) != nil || c.ClientID == "" || c.ClientSecret == "" {
		return nil
	}
	return &oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: endpoint, RedirectURL: baseURL + "/oauth2/callback/" + name}
}

func newAuth() *auth {
	local, err := loadWorkspace("data/", "")
	if err != nil {
		log.Fatal(err)
	}
	a := &auth{pending: make(map[string]pendingLogin), sessions: make(map[string]session), spaces: map[string]*Workspace{"local": local}, login: template.Must(template.ParseFiles("login.html"))}
	http.HandleFunc("GET /login", a.showLogin)
	http.HandleFunc("GET /home", a.home)
	http.HandleFunc("GET /avatar.jpg", a.profile)
	http.HandleFunc("POST /settings", a.profile)
	a.teams = loadTeams()
	http.HandleFunc("GET /join/{token}", a.join)
	http.HandleFunc("POST /join/{token}", a.join)
	http.HandleFunc("GET /projects/{project}/team", a.board)
	http.HandleFunc("POST /projects/{project}/team", a.board)
	http.HandleFunc("GET /auth/login", a.showLogin)
	if _, enabled := os.LookupEnv("TASKCLOUD_WEB_REDIS_URL"); enabled {
		http.HandleFunc("GET /login/callback", a.webCallback)
		http.HandleFunc("/logout/all", a.logout)
		http.HandleFunc("GET /login/code/poll", a.webPoll)
		http.HandleFunc("GET /login/device", a.deviceForm)
		http.HandleFunc("POST /login/device", a.deviceForm)
		http.HandleFunc("POST /login/device/confirm", a.deviceForm)
	} else {
		http.HandleFunc("GET /oauth2/callback/{provider}", a.callback)
	}
	http.HandleFunc("/logout", a.logout)
	return a
}

func (a *auth) serve(w http.ResponseWriter, r *http.Request) {
	if (a.web == nil && r.Host != host) || (a.web != nil && "https://"+r.Host != a.web.issuer) {
		http.Error(w, "Открой "+baseURL, 400)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	a.mu.Lock()
	now := time.Now()
	for k, v := range a.pending {
		if !now.Before(v.expires) {
			delete(a.pending, k)
		}
	}
	for k, v := range a.sessions {
		if !now.Before(v.expires) {
			delete(a.sessions, k)
		}
	}
	a.mu.Unlock()
	if a.web != nil && !a.webRequest(w, r) {
		return
	}
	serveWebRoutes(http.DefaultServeMux, w, r)
}
func readCookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}
func cookie(w http.ResponseWriter, name, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}
func (a *auth) board(w http.ResponseWriter, r *http.Request) {
	isOrder := strings.HasSuffix(r.Pattern, "/columns/order")
	if r.Method == "POST" && !isOrder && !strings.HasSuffix(r.Pattern, "/archive") && !strings.HasSuffix(r.Pattern, "/restore") && strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		if !parseUpload(w, r) {
			return
		}
	}
	sid := readCookie(r, "session_id")
	a.mu.Lock()
	space := a.spaces["local"]
	defer a.mu.Unlock()
	if sid != "" {
		space = a.sessions[sid].space
	}
	if space == nil {
		cookie(w, "session_id", "", -1)
		if jsonTaskSave(r) {
			uiError(w, r, "Требуется вход", 401)
			return
		}
		http.Redirect(w, r, "/login", 303)
		return
	}
	r = withUILanguage(r, space.ui().Language)
	if r.URL.Path == "/projects" {
		space.create(w, r)
		return
	}
	key := r.PathValue("project")
	if redirectProjectAlias(w, r, space) {
		return
	}
	target, i, t := a.resolve(space, key)
	if target == nil {
		uiError(w, r, "Нет доступа к проекту", 403)
		return
	}
	if r.Pattern == "POST /projects/{project}/archive" {
		if r.Method != "POST" || target != space || t.Members[space.user()].Role != owner {
			uiError(w, r, "Недостаточно прав", 403)
			return
		}
		target.mu.Lock()
		defer target.mu.Unlock()
		if target.boards[i].archiveProject(w, r) {
			http.Redirect(w, r, "/projects", 303)
		}
		return
	}
	if r.PathValue("board") == "" && strings.HasSuffix(r.URL.Path, "/team") {
		a.manage(w, r, space, key, t)
		return
	}
	rights := permissions(t.Members[space.user()].Role)
	if r.Method == "POST" && (!rights.Edit || (isOrder || r.PathValue("column") != "" || strings.HasSuffix(r.URL.Path, "/columns") || r.Pattern == "POST /projects/{project}/boards") && !rights.Manage) {
		uiError(w, r, "Недостаточно прав для изменения проекта", 403)
		return
	}
	if isOrder && strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0])) != "application/x-www-form-urlencoded" {
		http.Error(w, "Expected URL-encoded form", http.StatusUnsupportedMediaType)
		return
	}
	people := map[string]string{}
	for id, m := range t.Members {
		if id != "" && permissions(m.Role).Edit {
			people[id] = m.Name
		}
	}
	target.handle(w, r, i, space.ui(), a.projects(space), rights, people, a.archiveChoices(space))
}

func (a *auth) signedIn(r *http.Request) bool {
	id := readCookie(r, "session_id")
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[id]
	return id != "" && s.space != nil && time.Now().Before(s.expires)
}

func (a *auth) home(w http.ResponseWriter, r *http.Request) {
	if !a.signedIn(r) {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	a.projectHome(w, r)
}

func (a *auth) showLogin(w http.ResponseWriter, r *http.Request) {
	if a.signedIn(r) {
		http.Redirect(w, r, "/home", http.StatusFound)
		return
	}
	if r.URL.RawQuery != "" {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if a.web != nil && err == nil && len(q) == 1 && len(q["type"]) == 1 && q.Get("type") == "code" {
			a.startDevice(w, r)
			return
		}
		if err == nil && len(q) == 1 && len(q["type"]) == 1 && (q.Get("type") == "github" || q.Get("type") == "yandex") {
			a.start(w, r)
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	failed := readCookie(r, "login_failed") == "1"
	if failed {
		cookie(w, "login_failed", "", -1)
	}
	ui := profileUI{Language: "ru"}
	if readCookie(r, "language") == "en" {
		ui.Language = "en"
	}
	if err := a.login.Execute(w, struct {
		GitHub, Yandex, Failed bool
		UI                     profileUI
	}{a.web != nil || providerConfig("github") != nil, a.web != nil || providerConfig("yandex") != nil, failed, ui}); err != nil {
		log.Print(err)
	}
}
func randomID() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (a *auth) start(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("type")
	if a.web != nil {
		a.web.start(w, r, name)
		return
	}
	cfg := providerConfig(name)
	if cfg == nil {
		uiError(w, r, "Провайдер не настроен", 400)
		return
	}
	id := randomID()
	p := pendingLogin{name, randomID(), oauth2.GenerateVerifier(), time.Now().Add(10 * time.Minute)}
	a.mu.Lock()
	delete(a.pending, readCookie(r, "auth_session_id"))
	a.pending[id] = p
	a.mu.Unlock()
	cookie(w, "auth_session_id", id, 600)
	http.Redirect(w, r, cfg.AuthCodeURL(p.state, oauth2.S256ChallengeOption(p.verifier)), 302)
}

func (a *auth) callback(w http.ResponseWriter, r *http.Request) {
	fail := func() {
		cookie(w, "login_failed", "1", 60)
		http.Redirect(w, r, "/login", 303)
	}
	key := readCookie(r, "auth_session_id")
	q := r.URL.Query()
	a.mu.Lock()
	p, ok := a.pending[key]
	if !ok || p.provider != r.PathValue("provider") || len(q["state"]) != 1 || p.state != q.Get("state") || !time.Now().Before(p.expires) {
		a.mu.Unlock()
		fail()
		return
	}
	delete(a.pending, key)
	a.mu.Unlock()
	cookie(w, "auth_session_id", "", -1)
	cfg := providerConfig(p.provider)
	if cfg == nil || q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
		fail()
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	token, err := cfg.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(p.verifier))
	if err != nil {
		fail()
		return
	}
	id, login, ok := profile(ctx, p.provider, token.AccessToken)
	if !ok {
		fail()
		return
	}
	user := legacyWorkspaceID(p.provider, id)
	a.mu.Lock()
	defer a.mu.Unlock()
	space := a.spaces[user]
	if space == nil {
		space, err = loadWorkspace("data/users/"+user+"/", login+" · "+p.provider)
		if err != nil {
			fail()
			return
		}
		a.spaces[user] = space
	}
	sid := randomID()
	delete(a.sessions, readCookie(r, "session_id"))
	a.sessions[sid] = session{space, time.Now().Add(12 * time.Hour)}
	cookie(w, "session_id", sid, 43200)
	cookie(w, "language", space.prefs.Language, 31536000)
	if token := readCookie(r, "join_pending"); len(token) == 43 {
		if _, err := base64.RawURLEncoding.DecodeString(token); err == nil {
			cookie(w, "join_pending", "", -1)
			http.Redirect(w, r, "/join/"+token, 303)
			return
		}
	}
	http.Redirect(w, r, "/projects", 303)
}

func profile(ctx context.Context, provider, token string) (string, string, bool) {
	url, scheme := "https://api.github.com/user", "Bearer "
	if provider == "yandex" {
		url, scheme = "https://login.yandex.ru/info?format=json", "OAuth "
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("Authorization", scheme+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", false
	}
	defer res.Body.Close()
	var p struct {
		ID    json.Number
		Login string
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&p) != nil || p.ID == "" {
		return "", "", false
	}
	if p.Login == "" {
		p.Login = "Пользователь"
	}
	return p.ID.String(), p.Login, true
}
func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if a.web != nil && r.URL.Path == "/logout/all" {
		a.web.revokeAll(r)
	}
	a.mu.Lock()
	delete(a.sessions, readCookie(r, "session_id"))
	delete(a.pending, readCookie(r, "auth_session_id"))
	a.mu.Unlock()
	if a.web != nil {
		if id := webID(r, "session_id"); id != "" && a.web.db.Del(r.Context(), "session:"+id).Err() != nil {
			w.WriteHeader(503)
			return
		}
		webCookie(w, "auth_session_id", "", -1)
	}
	// Plain HTTP is only intended for the standalone loopback version.
	hostname := r.Host
	if h, _, err := net.SplitHostPort(hostname); err == nil {
		hostname = h
	}
	hostname = strings.Trim(hostname, "[]")
	loopback := strings.EqualFold(hostname, "localhost") || net.ParseIP(hostname).IsLoopback()
	for _, name := range []string{"session_id", "auth_session_id", "join_pending"} {
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || !loopback, MaxAge: -1})
	}
	w.Header().Set("Location", "/login")
	w.WriteHeader(http.StatusFound)
}

type archiveChoice struct{ ID, Name string }

// Caller holds a.mu. Enumerate the session owner's boards, never the viewed team's.
func (a *auth) archiveChoices(space *Workspace) []archiveChoice {
	var choices []archiveChoice
	for i, b := range space.boards {
		key := space.key(i)
		target, _, membership := a.resolve(space, key)
		if target == space && membership.Members[space.user()].Role == owner {
			choices = append(choices, archiveChoice{ID: key, Name: b.name})
		}
	}
	return choices
}
