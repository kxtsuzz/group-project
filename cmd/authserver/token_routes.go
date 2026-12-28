package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"kanban/internal/authclients"
	"kanban/internal/authgrant"
	"kanban/internal/authkeys"
	"kanban/internal/authsessions"
	"kanban/internal/authstate"
	"net/http"
	"net/url"
)

func registerTokenRoute(mux *http.ServeMux, issuer string, db *sql.DB, devices *authstate.DeviceStore) {
	keys := authkeys.Store{DB: db}
	clients, sessions := authclients.Store{DB: db}, authsessions.Store{DB: db}
	signer := authsessions.JWTSigner{Issuer: issuer, Active: keys.Active}
	refresh := authgrant.NewRefreshHandler(clients, sessions, signer)
	var device http.Handler
	if devices != nil {
		device = authgrant.NewDeviceGrantHandler(clients, devices, sessions, signer)
	}
	exchange := authgrant.NewExchangeHandler(issuer, db)
	mux.HandleFunc("/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		reject := func(reason string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": reason})
		}
		if len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			reject("invalid_request")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			reject("invalid_request")
			return
		}
		params, err := url.ParseQuery(string(body))
		if err != nil {
			reject("invalid_request")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		g := params["grant_type"]
		if len(g) != 1 || g[0] == "" {
			reject("invalid_request")
			return
		}
		switch authgrant.Kind(g[0]) {
		case authgrant.Code:
			if devices == nil || devices.Redis == nil {
				reject("unsupported_grant_type")
				return
			}
			exchangeCode(w, r, params, db, authstate.CodeStore{Redis: devices.Redis}, signer)
		case authgrant.Device:
			if device == nil {
				reject("unsupported_grant_type")
				return
			}
			device.ServeHTTP(w, r)
		case authgrant.Refresh:
			refresh.ServeHTTP(w, r)
		case authgrant.Exchange:
			exchange.ServeHTTP(w, r)
		default:
			reject("unsupported_grant_type")
		}
	})
}
