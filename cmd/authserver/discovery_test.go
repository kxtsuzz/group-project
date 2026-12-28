package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestDiscovery(t *testing.T) {
	const origin = "https://auth.example.test"
	for _, enabled := range []bool{false, true} {
		mux := http.NewServeMux()
		registerDiscovery(mux, origin, enabled, false)
		request := func(method, query string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "http://wrong.example/.well-known/oauth-authorization-server"+query, nil)
			r.Header.Set("X-Forwarded-Host", "wrong.example")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			return w
		}
		w := request("GET", "")
		var doc map[string]any
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &doc) != nil {
			t.Fatal(w.Body.String())
		}
		grants := []any{"refresh_token", "urn:ietf:params:oauth:grant-type:token-exchange"}
		if enabled {
			grants = append(grants, "urn:ietf:params:oauth:grant-type:device_code")
			if doc["device_authorization_endpoint"] != origin+"/oauth2/device/authorize" || !reflect.DeepEqual(doc["code_challenge_methods_supported"], []any{"S256"}) {
				t.Fatal(doc)
			}
		} else if doc["device_authorization_endpoint"] != nil || doc["code_challenge_methods_supported"] != nil {
			t.Fatal(doc)
		}
		if doc["issuer"] != origin || doc["token_endpoint"] != origin+"/oauth2/token" || doc["jwks_uri"] != origin+"/oauth2/jwks" || !reflect.DeepEqual(doc["grant_types_supported"], grants) || doc["client_id_metadata_document_supported"] != false || doc["authorization_endpoint"] != nil {
			t.Fatal(doc)
		}
		if bad := request("POST", ""); bad.Code != 405 || bad.Header().Get("Allow") != "GET" {
			t.Fatal(bad.Code)
		}
		if bad := request("GET", "?issuer=other"); bad.Code != 400 {
			t.Fatal(bad.Code)
		}
	}
}
