package authsessions

import (
	"errors"
	"net/url"
	"strings"
	"time"
)

const RefreshTTL = 30 * 24 * time.Hour

var (
	ErrInvalidTarget = errors.New("authsessions: invalid target")
	ErrAccessDenied  = errors.New("authsessions: access denied")

	ErrInvalidGrant = errors.New("authsessions: invalid grant")
	ErrInvalidInput = errors.New("authsessions: invalid input")
)

// Grant describes granted scopes after authorization, not an optional scope request.
type Grant struct {
	ClientID, UserID, Resource string
	Scopes                     []string
}

type Session struct {
	Grant
	CreatedAt, ExpiresAt time.Time
}

func (g Grant) Validate() error {
	if strings.TrimSpace(g.ClientID) == "" || strings.TrimSpace(g.UserID) == "" || len(g.Scopes) == 0 || strings.ContainsAny(g.Resource, "# \t\r\n") {
		return ErrInvalidInput
	}
	u, err := url.Parse(g.Resource)
	if err != nil || !u.IsAbs() || (u.Host == "" && u.Opaque == "" && u.Path == "") || ((u.Scheme == "http" || u.Scheme == "https") && u.Hostname() == "") {
		return ErrInvalidInput
	}
	seen := map[string]bool{}
	for _, s := range g.Scopes {
		switch s {
		case "core:read:write", "mcp:read:write", "admin:read:write":
		default:
			return ErrInvalidInput
		}
		if seen[s] {
			return ErrInvalidInput
		}
		seen[s] = true
	}
	return nil
}
