package authsessions

import (
	"errors"
	"testing"
	"time"
)

func TestIssuedGrantValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid bool
		edit  func(*Grant)
	}{
		{"core grant", true, nil},
		{"all supported scopes", true, func(g *Grant) { g.Scopes = []string{"mcp:read:write", "admin:read:write", "core:read:write"} }},
		{"absolute resource URN", true, func(g *Grant) { g.Resource = "urn:example:tasks" }},
		{"missing client", false, func(g *Grant) { g.ClientID = "" }},
		{"missing user", false, func(g *Grant) { g.UserID = "" }},
		{"missing resource", false, func(g *Grant) { g.Resource = "" }},
		{"relative resource", false, func(g *Grant) { g.Resource = "/tasks" }},
		{"fragment in resource", false, func(g *Grant) { g.Resource = "https://core.example/tasks#board" }},
		{"missing HTTP host", false, func(g *Grant) { g.Resource = "https:///tasks" }},
		{"no issued scopes", false, func(g *Grant) { g.Scopes = nil }},
		{"empty scope", false, func(g *Grant) { g.Scopes = []string{""} }},
		{"unknown scope", false, func(g *Grant) { g.Scopes = []string{"example:read"} }},
		{"grant type is not a scope", false, func(g *Grant) { g.Scopes = []string{"authorization_code"} }},
		{"duplicate scope", false, func(g *Grant) { g.Scopes = []string{"mcp:read:write", "mcp:read:write"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := Grant{ClientID: "example-client", UserID: "example-user", Resource: "https://core.example/tasks", Scopes: []string{"core:read:write"}}
			if tc.edit != nil {
				tc.edit(&g)
			}
			err := g.Validate()
			if tc.valid && err != nil {
				t.Fatalf("Validate() = %v; want nil", err)
			}
			if !tc.valid && !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("Validate() = %v; want ErrInvalidInput", err)
			}
		})
	}
}

func TestRefreshTTLMatchesThirtyDays(t *testing.T) {
	const want = 720 * time.Hour
	if RefreshTTL != want {
		t.Fatalf("refresh TTL = %v; want %v", RefreshTTL, want)
	}
}
