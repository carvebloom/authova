package sqlstore

import (
	"errors"
	"reflect"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
)

func TestRewrapScopedCompositeSeek(t *testing.T) {
	spec, err := rewrapTarget("app", "oauth_consents", []string{"user", "client"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	clause, args := spec.pageFilter("app", []string{"user", "client"}, 100)
	if clause != "app_id=? AND ((user_id>?) OR (user_id=? AND client_id>?))" ||
		!reflect.DeepEqual(args, []any{"app", "user", "user", "client", 100}) {
		t.Fatalf("unexpected seek %s %v", clause, args)
	}
	for _, tc := range []struct {
		app, table string
		after      []string
		limit      int
	}{
		{"app", "operators", nil, 50}, {"", "users", nil, 50}, {"app", "unknown", nil, 50},
		{"app", "oauth_consents", []string{"incomplete"}, 10}, {"app", "users", nil, 0}, {"app", "users", nil, 501},
	} {
		if _, err := rewrapTarget(tc.app, tc.table, tc.after, tc.limit); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("unexpected acceptance for %s", tc.table)
		}
	}
}
