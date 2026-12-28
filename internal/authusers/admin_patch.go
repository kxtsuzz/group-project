package authusers

import (
	"context"
	"database/sql"
	"errors"
)

type AdminPatch struct {
	Active      *bool
	SystemRole  *string
	DisplayName *string
}

var (
	ErrActorNotFound  = errors.New("authusers: actor not found")
	ErrRoleDenied     = errors.New("authusers: system administrator required")
	ErrSelfForbidden  = errors.New("authusers: cannot patch own account")
	ErrTargetNotFound = errors.New("authusers: target not found")
	ErrInvalidPatch   = errors.New("authusers: invalid patch")
)

// PatchByAdmin refreshes the actor's authorization under lock instead of relying
// on the role observed by HTTP authentication before the transaction.
func (s Store) PatchByAdmin(ctx context.Context, actorID, targetID string, p AdminPatch) (*User, error) {
	if s.DB == nil {
		return nil, errMissingDB
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids := []string{actorID}
	if actorID < targetID {
		ids = append(ids, targetID)
	} else if actorID > targetID {
		ids = []string{targetID, actorID}
	}
	records := make(map[string]*User, 2)
	for _, id := range ids {
		u, err := scanUser(tx.QueryRowContext(ctx, "SELECT "+userCols+" FROM auth_users WHERE user_id=$1 FOR UPDATE", id))
		if err != nil {
			return nil, err
		}
		records[id] = u
	}
	actor := records[actorID]
	if actor == nil {
		return nil, ErrActorNotFound
	}
	if !actor.Active {
		return nil, ErrBlocked
	}
	if !actor.CanAdminister() {
		return nil, ErrRoleDenied
	}
	if records[targetID] == nil {
		return nil, ErrTargetNotFound
	}
	if actorID == targetID {
		return nil, ErrSelfForbidden
	}
	if p.Active == nil && p.SystemRole == nil && p.DisplayName == nil {
		return nil, ErrInvalidPatch
	}
	if p.SystemRole != nil && *p.SystemRole != RoleUser && *p.SystemRole != RoleAdmin {
		return nil, ErrInvalidPatch
	}
	// AUT-19 timestamps every accepted PATCH, including one carrying unchanged values.
	u, err := scanUser(tx.QueryRowContext(ctx, "UPDATE auth_users SET active=COALESCE($2,active), system_role=COALESCE($3,system_role), display_name=COALESCE($4,display_name), updated_at=clock_timestamp() WHERE user_id=$1 RETURNING "+userCols, targetID, p.Active, p.SystemRole, p.DisplayName))
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, ErrTargetNotFound
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return u, nil
}
