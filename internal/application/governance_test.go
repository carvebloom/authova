package application

import (
	"errors"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"testing"
	"time"
)

type limitedAdmin struct {
	ports.GovernanceTx
	rule ports.Rule
}

func (t limitedAdmin) Rule(string, bool) (ports.Rule, error) { return t.rule, nil }

func TestAdminRestrictionsNeverGrantAuthority(t *testing.T) {
	s := Service{now: func() time.Time { return time.Unix(100, 0) }}
	a := domain.Operator{AppID: "app", Role: "admin", ID: "principal"}
	for _, test := range []struct {
		profile string
		expires int64
		action  string
		ok      bool
	}{
		{"support", 101, "appeal", true}, {"support", 100, "appeal", false}, {"support", 101, "management", false},
		{"security", 101, "signout", true}, {"security", 101, "reset_password", false}, {"security", 101, "work", false},
		{"readonly", 0, "appeal", false}, {"security", 99, "management", false}, {"unexpected", 0, "management", false},
		{"default", 0, "management", true},
	} {
		tx := limitedAdmin{rule: ports.Rule{Profile: test.profile, Expires: test.expires}}
		if err := s.allowed(tx, a, test.action); (err == nil) != test.ok {
			t.Errorf("unexpected permission for %+v", test)
		}
		auditor := a
		auditor.Role = "auditor"
		if !errors.Is(s.allowed(tx, auditor, test.action), domain.ErrForbidden) {
			t.Fatal("auditor elevated")
		}
	}
}
func TestJobEnvelopeMismatch(t *testing.T) {
	for _, payload := range []string{`null`, `{"id":"a","revision":1,"kind":"review","state":"pending","expires":1}`, `{"id":"b","revision":1,"kind":"review","state":"pending","expires":1,"command":{}}`} {
		if _, e := readJob(ports.Work{ID: "a", Revision: 1, Kind: "review", State: "pending", Expires: 1, Payload: []byte(payload)}); !errors.Is(e, domain.ErrUnavailable) {
			t.Fatal("accepted incomplete or mismatched envelope")
		}
	}
}
