package integration

import (
	"context"
	"errors"
	"fmt"
	"github.com/carvebloom/authova/internal/domain"
	"testing"
)

func TestFixtureDiagnosticsDoNotExposeDriverDetails(t *testing.T) {
	cases := []struct {
		phase string
		err   error
		want  string
	}{
		{"APP_CREATE", fmt.Errorf("private-canary: %w", domain.ErrConflict), "FIXTURE_PHASE=APP_CREATE CODE=CONFLICT"},
		{"SCHEMA_CHECK", errors.New("private-canary DSN user password"), "FIXTURE_PHASE=SCHEMA_CHECK CODE=UNKNOWN"},
		{"private-canary", context.DeadlineExceeded, "FIXTURE_PHASE=UNKNOWN CODE=DEADLINE"},
		{"STORE_OPEN", context.Canceled, "FIXTURE_PHASE=STORE_OPEN CODE=CANCELED"},
	}
	for _, c := range cases {
		if got := fixtureFailure(c.phase, c.err); got != c.want {
			t.Fatal("unsafe or incorrect fixture diagnostic")
		}
	}
}
