package authclients

import "testing"

func TestRegistrationValidateTable(t *testing.T) {
	const device = "urn:ietf:params:oauth:grant-type:device_code"
	const exchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	for _, tc := range []struct {
		name   string
		valid  bool
		change func(*Registration)
	}{
		{"public", true, nil},
		{"confidential with description", true, func(r *Registration) {
			r.Type = "confidential"
			s := "Командная доска"
			r.Description = &s
		}},
		{"empty description", true, func(r *Registration) { s := ""; r.Description = &s }},
		{"allowed callback set", true, func(r *Registration) {
			r.RedirectURIs = []string{"https://app.example/callback?branch=a", "http://127.0.0.1:53121/callback", "http://localhost:49152/"}
		}},
		{"all grants and scopes", true, func(r *Registration) {
			r.GrantTypes = []string{"refresh_token", device, "authorization_code", exchange}
			r.AllowedScopes = []string{"mcp:read:write", "admin:read:write", "core:read:write"}
		}},
		{"device grant alone", true, func(r *Registration) { r.GrantTypes = []string{device} }},
		{"missing name", false, func(r *Registration) { r.Name = "" }},
		{"missing type", false, func(r *Registration) { r.Type = "" }},
		{"cimd not registered", false, func(r *Registration) { r.Type = "cimd" }},
		{"missing redirects", false, func(r *Registration) { r.RedirectURIs = nil }},
		{"empty redirects", false, func(r *Registration) { r.RedirectURIs = []string{} }},
		{"empty redirect string", false, func(r *Registration) { r.RedirectURIs = []string{""} }},
		{"relative callback", false, func(r *Registration) { r.RedirectURIs = []string{"/callback"} }},
		{"host missing", false, func(r *Registration) { r.RedirectURIs = []string{"https:///callback"} }},
		{"remote http", false, func(r *Registration) { r.RedirectURIs = []string{"http://app.example/callback"} }},
		{"unenumerated loopback", false, func(r *Registration) { r.RedirectURIs = []string{"http://[::1]:49152/callback"} }},
		{"other scheme", false, func(r *Registration) { r.RedirectURIs = []string{"ftp://localhost/callback"} }},
		{"duplicate redirect", false, func(r *Registration) { r.RedirectURIs = append(r.RedirectURIs, r.RedirectURIs[0]) }},
		{"missing grants", false, func(r *Registration) { r.GrantTypes = nil }},
		{"empty grants", false, func(r *Registration) { r.GrantTypes = []string{} }},
		{"duplicate grant", false, func(r *Registration) { r.GrantTypes = []string{"authorization_code", "authorization_code"} }},
		{"unknown grant", false, func(r *Registration) { r.GrantTypes = []string{"authorization_code", "example_grant"} }},
		{"refresh without auth code", false, func(r *Registration) { r.GrantTypes = []string{device, "refresh_token"} }},
		{"missing scopes", false, func(r *Registration) { r.AllowedScopes = nil }},
		{"empty scopes", false, func(r *Registration) { r.AllowedScopes = []string{} }},
		{"duplicate scope", false, func(r *Registration) { r.AllowedScopes = []string{"core:read:write", "core:read:write"} }},
		{"unknown scope", false, func(r *Registration) { r.AllowedScopes = []string{"mcp:read:write", "example:read"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Registration{Name: "Доска", Type: "public", RedirectURIs: []string{"https://app.example/callback"}, GrantTypes: []string{"authorization_code"}, AllowedScopes: []string{"core:read:write"}}
			if tc.change != nil {
				tc.change(&r)
			}
			if err := r.Validate(); (err == nil) != tc.valid {
				t.Errorf("Validate() error = %v; want valid = %t", err, tc.valid)
			}
		})
	}
}
