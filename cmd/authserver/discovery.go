package main

import (
	"encoding/json"
	"kanban/internal/authgrant"
	"net/http"
)

const discoveryPath = "/.well-known/oauth-authorization-server"

// Use the validated issuer from startup, never the incoming Host or forwarded headers.
func registerDiscovery(mux *http.ServeMux, issuer string, devices, browser bool) {
	grants := []authgrant.Kind{authgrant.Refresh, authgrant.Exchange}
	metadata := map[string]any{
		"issuer":                                issuer,
		"token_endpoint":                        issuer + "/oauth2/token",
		"jwks_uri":                              issuer + "/oauth2/jwks",
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post"},
		"client_id_metadata_document_supported": false,
		"scopes_supported":                      []string{"mcp:read:write", "core:read:write", "admin:read:write"},
	}
	if devices {
		grants = append(grants, authgrant.Device)
		metadata["device_authorization_endpoint"] = issuer + "/oauth2/device/authorize"
		metadata["code_challenge_methods_supported"] = []string{"S256"}
	}
	if browser {
		grants = append(grants, authgrant.Code)
		metadata["authorization_endpoint"] = issuer + "/oauth2/authorize"
		metadata["response_types_supported"] = []string{"code"}
		metadata["response_modes_supported"] = []string{"query"}
		metadata["code_challenge_methods_supported"] = []string{"S256"}
	}
	metadata["grant_types_supported"] = grants
	mux.HandleFunc(discoveryPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.RawQuery != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_request"})
			return
		}
		_ = json.NewEncoder(w).Encode(metadata)
	})
}
