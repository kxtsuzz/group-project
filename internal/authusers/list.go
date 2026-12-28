package authusers

import (
	"context"
	"errors"
)

// List returns every user, including blocked accounts. The caller must authorize
// this administrative operation before calling List.
func (s Store) List(ctx context.Context) ([]User, error) {
	if s.DB == nil {
		return nil, errors.New("authusers: missing database")
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT "+userCols+" FROM auth_users ORDER BY created_at, user_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]User, 0)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.IDP, &u.IDPUserID, &u.DisplayName, &u.SystemRole, &u.Active, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
