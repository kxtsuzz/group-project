package authusers

import (
	"errors"
	"strings"
	"time"
)

const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

var (
	ErrInvalidIdentity = errors.New("authusers: invalid provider identity")
	ErrBlocked         = errors.New("authusers: account blocked")
)

// User holds authorization-server roles, distinct from roles on a board.
type User struct {
	ID          string    `json:"user_id"`
	IDP         string    `json:"idp"`
	IDPUserID   string    `json:"idp_user_id"`
	DisplayName string    `json:"display_name"`
	SystemRole  string    `json:"system_role"`
	Active      bool      `json:"active"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (u User) CanAdminister() bool { return u.Active && u.SystemRole == RoleAdmin }

// Identity is supplied only after the provider has authenticated the user.
// DisplayName is a snapshot, never an identifier or a privilege claim.
type Identity struct{ IDP, IDPUserID, DisplayName string }

func (i Identity) Validate() error {
	if (i.IDP != "github" && i.IDP != "yandex") || strings.TrimSpace(i.IDPUserID) == "" {
		return ErrInvalidIdentity
	}
	return nil
}
