package authusers

import (
	"errors"
	"testing"
)

func TestIdentityValidate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input Identity
		valid bool
	}{
		{"github identity", Identity{IDP: "github", IDPUserID: "1001", DisplayName: "Пример"}, true},
		{"same external id at yandex", Identity{IDP: "yandex", IDPUserID: "1001", DisplayName: "Пример"}, true},
		{"identity independent of display name", Identity{IDP: "github", IDPUserID: "1002"}, true},
		{"missing provider", Identity{IDPUserID: "1001"}, false},
		{"unknown provider", Identity{IDP: "example", IDPUserID: "1001"}, false},
		{"missing external id", Identity{IDP: "github", DisplayName: "1001"}, false},
		{"blank external id", Identity{IDP: "yandex", IDPUserID: "   "}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.input.Validate()
			if tc.valid && err != nil {
				t.Fatalf("Validate() = %v; want nil", err)
			}
			if !tc.valid && !errors.Is(err, ErrInvalidIdentity) {
				t.Fatalf("Validate() = %v; want ErrInvalidIdentity", err)
			}
		})
	}
}

func TestUserCanAdminister(t *testing.T) {
	for _, tc := range []struct {
		name, role   string
		active, want bool
	}{
		{"active system admin", "admin", true, true},
		{"blocked system admin", "admin", false, false},
		{"regular user", "user", true, false},
		{"blocked regular user", "user", false, false},
		{"board ownership is not system authority", "owner", true, false},
		{"board administrator role is not a system role", "project_admin", true, false},
		{"board membership is not system authority", "member", true, false},
		{"observer", "observer", true, false},
		{"missing role", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := User{ID: "test-user", IDP: "github", IDPUserID: "1001", DisplayName: "admin", SystemRole: tc.role, Active: tc.active}
			if got := u.CanAdminister(); got != tc.want {
				t.Errorf("CanAdminister() = %t; want %t", got, tc.want)
			}
		})
	}
}
