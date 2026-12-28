package main

import (
	"fmt"
	"net/http"
	"strings"
)

const missingPage = `<!doctype html><html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>404 · TaskCloud</title><link rel="stylesheet" href="/board.css"></head><body><main style="max-width:36rem;padding:1rem;margin:3rem auto"><small>TaskCloud · 404</small><h1>%s</h1><p>%s</p><nav><a href="/projects/catalog">%s</a> · <a href="/login">%s</a></nav></main></body></html>`

// Only the standard mux's generated not-found response is replaced; a registered
// handler's 404 and the mux's 405/Allow and canonical redirects remain untouched.
type routeFallback struct {
	http.ResponseWriter
	r        *http.Request
	replaced bool
}

func (f *routeFallback) WriteHeader(code int) {
	if code != http.StatusNotFound {
		f.ResponseWriter.WriteHeader(code)
		return
	}
	f.replaced = true
	h := f.Header()
	h.Del("Content-Length")
	h.Set("Cache-Control", "no-store")
	api := strings.HasPrefix(f.r.URL.Path, "/api/")
	if api {
		h.Set("Content-Type", "application/json")
	} else {
		h.Set("Content-Type", "text/html; charset=utf-8")
	}
	f.ResponseWriter.WriteHeader(code)
	if f.r.Method == "HEAD" {
		return
	}
	if api {
		fmt.Fprint(f.ResponseWriter, `{"error":"not_found"}`)
		return
	}
	lang := readCookie(f.r, "language")
	if lang != "ru" && lang != "en" {
		lang = "ru"
		first := strings.ToLower(strings.SplitN(f.r.Header.Get("Accept-Language"), ",", 2)[0])
		if first == "en" || strings.HasPrefix(first, "en-") {
			lang = "en"
		}
	}
	if lang == "en" {
		fmt.Fprintf(f.ResponseWriter, missingPage, "en", "Page not found", "This link does not lead to a page. Open your project catalog or sign in.", "Project catalog", "Sign in")
		return
	}
	fmt.Fprintf(f.ResponseWriter, missingPage, "ru", "Страница не найдена", "По этой ссылке нет страницы. Открой каталог проектов или войди в аккаунт.", "Каталог проектов", "Войти")
}
func (f *routeFallback) Write(b []byte) (int, error) {
	if f.replaced {
		return len(b), nil
	}
	return f.ResponseWriter.Write(b)
}
func serveWebRoutes(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) {
	handler, pattern := mux.Handler(r)
	if pattern != "" {
		mux.ServeHTTP(w, r)
		return
	}
	handler.ServeHTTP(&routeFallback{ResponseWriter: w, r: r}, r)
}
