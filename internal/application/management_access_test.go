package application

import (
	"errors"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
)

func TestManagementAccessMatrix(t *testing.T) {
	requests := [...]ManagementAccess{{}, {Private: true}, {Write: true}, {Private: true, Write: true}}
	for _, tc := range []struct {
		role, app string
		// Metadata read, private read, metadata write, private write.
		allow [4]bool
	}{
		{"owner", "", [4]bool{true, true, true, true}},
		{"owner", "bound", [4]bool{true, true, true, true}},
		{"admin", "", [4]bool{true, true, true, true}},
		{"admin", "bound", [4]bool{true, true, true, true}},
		{"auditor", "", [4]bool{true, false, false, false}},
		{"auditor", "bound", [4]bool{true, true, false, false}},
		{"", "", [4]bool{}},
		{"unrecognized", "bound", [4]bool{}},
	} {
		for i, access := range requests {
			var want error = domain.ErrForbidden
			if tc.allow[i] {
				want = nil
			}
			err := access.authorize(domain.Operator{Role: tc.role, AppID: tc.app})
			if !errors.Is(err, want) {
				t.Errorf("role=%q app=%q access=%+v: got %v want %v", tc.role, tc.app, access, err, want)
			}
		}
	}
}
