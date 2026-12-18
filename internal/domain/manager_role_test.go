package domain

import "testing"

func TestManagerRoleBoundary(t *testing.T) {
	for _, tc := range []struct {
		role         ManagerRole
		valid, write bool
	}{
		{"owner", true, true},
		{"admin", true, true},
		{"auditor", true, false},
		{"member", false, false},
		{"operator", false, false},
		{"Admin", false, false},
		{"admin ", false, false},
		{"", false, false},
	} {
		if tc.role.Valid() != tc.valid || tc.role.CanWrite() != tc.write {
			t.Errorf("unexpected management eligibility for %q", tc.role)
		}
	}
}
