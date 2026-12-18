package application

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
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
		if err := s.Accounts().allowed(tx, a, test.action); (err == nil) != test.ok {
			t.Errorf("unexpected permission for %+v", test)
		}
		auditor := a
		auditor.Role = "auditor"
		if !errors.Is(s.Accounts().allowed(tx, auditor, test.action), domain.ErrForbidden) {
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

func TestReviewPolicyMatchesSubmission(t *testing.T) {
	s := Service{}
	for _, policy := range []string{"default", "strict"} {
		rights, err := s.Accounts().OperationAccess(limitedAdmin{rule: ports.Rule{Profile: policy}}, domain.Operator{Role: "owner"})
		if err != nil || len(rights.Actions) != 8 || rights.Direct != (policy == "default") {
			t.Fatal("owner policy")
		}
		for _, action := range rights.Actions {
			individual := policy == "strict" && (action == "clear_flag" || action == "disable" || action == "enable" || action == "reset_password")
			if slices.Contains(rights.ReviewActions, action) != individual || slices.Contains(rights.BulkReviewActions, action) != (policy == "strict") {
				t.Errorf("wrong approval rule for %s/%s", policy, action)
			}
		}
	}
}

func TestUnknownActionCannotEnterApprovalQueue(t *testing.T) {
	if needsReview("not_an_operation", 2) {
		t.Fatal("unknown action queued")
	}
	if err := permits("support", "not_an_operation"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("unexpected access")
	}
}

func TestProfileActionMatrix(t *testing.T) {
	all := []string{"disable", "enable", "flag", "clear_flag", "appeal", "reject_appeal", "signout", "reset_password"}
	s := (&Service{}).Accounts()
	actor := domain.Operator{ID: ID(), AppID: ID(), Role: "admin"}
	for profile, want := range map[string][]string{
		"default":  all,
		"security": {"disable", "flag", "clear_flag", "signout"},
		"support":  {"appeal", "reject_appeal"},
		"readonly": {},
		"":         {},
	} {
		rights, err := s.OperationAccess(limitedAdmin{rule: ports.Rule{Profile: profile}}, actor)
		if err != nil || !slices.Equal(rights.Actions, want) {
			t.Errorf("unexpected actions for %q: %v, %v", profile, rights.Actions, err)
		}
	}
}
