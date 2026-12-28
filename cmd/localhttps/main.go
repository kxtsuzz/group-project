// Local HTTPS entry point for the existing loopback OAuth registrations.
package main

import (
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"
)

const addr = "127.0.0.1:9443"
const legacy = "127.0.0.1:8787"

func redirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Host != legacy || r.Method != "GET" {
		http.Error(w, "Open https://"+addr+"/login", 400)
		return
	}
	target := "https://" + addr + "/login"
	switch r.URL.Path {
	case "/oauth2/callback/github", "/oauth2/callback/yandex", "/login":
		target = "https://" + addr + r.URL.RequestURI()
	}
	http.Redirect(w, r, target, 302)
}
func proxy(port string) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(&url.URL{Scheme: "http", Host: "127.0.0.1:" + port})
		p.Out.Host = addr
	}}
}
func routes(web, auth http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr {
			http.Error(w, "Invalid host", 400)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/oauth2/") || strings.HasPrefix(r.URL.Path, "/users/") || strings.HasPrefix(r.URL.Path, "/admin/") || r.URL.Path == "/.well-known/oauth-authorization-server" {
			auth.ServeHTTP(w, r)
			return
		}
		web.ServeHTTP(w, r)
	})
}
func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: localhttps cert.pem key.pem")
	}
	secure := &http.Server{Addr: addr, Handler: routes(proxy("8790"), proxy("8791")), ReadHeaderTimeout: 5 * time.Second}
	if os.Getenv("TASKCLOUD_LOCAL_CALLBACK") == "1" {
		old := &http.Server{Addr: legacy, Handler: http.HandlerFunc(redirect), ReadHeaderTimeout: 5 * time.Second}
		go func() { log.Fatal(old.ListenAndServe()) }()
	}
	log.Fatal(secure.ListenAndServeTLS(os.Args[1], os.Args[2]))
}
