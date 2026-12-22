package application

import (
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/google/uuid"
)

type ruleReader interface {
	Rule(string, bool) (ports.Rule, error)
}
type managerReader interface {
	ruleReader
	CurrentManager(string, bool) (string, error)
}

type RuleChange struct {
	ports.Rule
	Reason string `json:"reason"`
}

func (s AccountsService) ChangeRule(t ruleChangeTx, a domain.Operator, app string, c RuleChange) error {
	if a.Role != "owner" {
		return domain.ErrForbidden
	}
	if !ValidReason(c.Reason) || c.Revision < 0 {
		return domain.ErrInvalid
	}
	if err := t.LockOwners(); err != nil {
		return err
	}
	if c.Principal == "" {
		if c.Profile != "strict" && c.Profile != "default" || c.Expires != 0 {
			return domain.ErrInvalid
		}
	} else {
		if !canonicalID(c.Principal) {
			return domain.ErrInvalid
		}
		role, err := t.AdminRole(c.Principal)
		if err != nil {
			return err
		}
		if role != "admin" {
			return domain.ErrForbidden
		}
		switch c.Profile {
		case "default", "readonly":
			if c.Expires != 0 {
				return domain.ErrInvalid
			}
		case "support", "security":
			if c.Expires <= s.deps.Now().Unix() || c.Expires > s.deps.Now().Add(30*24*time.Hour).Unix() {
				return domain.ErrInvalid
			}
		default:
			return domain.ErrInvalid
		}
	}
	old, err := t.Rule(c.Principal, true)
	if err != nil {
		return err
	}
	if old.Revision != c.Revision {
		return domain.ErrConflict
	}
	if err = t.SaveRule(c.Rule); err != nil {
		return err
	}
	return t.Audit(audit(s.deps, app, a.ID, "policy."+c.Profile, c.Principal, c.Reason))
}

func canonicalID(id string) bool {
	u, e := uuid.Parse(id)
	return e == nil && id == u.String() && u != uuid.Nil
}

type OperationAccess struct {
	Direct            bool     `json:"direct"`
	Review            bool     `json:"review"`
	ReviewActions     []string `json:"review_actions"`
	BulkReviewActions []string `json:"bulk_review_actions"`
	Actions           []string `json:"actions"`
}

func (s AccountsService) OperationAccess(t ruleReader, a domain.Operator) (OperationAccess, error) {
	access := OperationAccess{Actions: []string{}, ReviewActions: []string{}, BulkReviewActions: []string{}}
	rule, e := t.Rule("", false)
	if e != nil {
		return access, e
	}
	p, e := s.effectiveProfile(t, a)
	if e != nil {
		return access, e
	}
	access.Review = rule.Profile != "default"
	access.Direct = !access.Review && p == "default"
	for _, rule := range accountActions {
		k := rule.name
		if permits(p, k) == nil {
			access.Actions = append(access.Actions, k)
			if access.Review && needsReview(k, 1) {
				access.ReviewActions = append(access.ReviewActions, k)
			}
			if access.Review && needsReview(k, 2) {
				access.BulkReviewActions = append(access.BulkReviewActions, k)
			}
		}
	}
	return access, nil
}
func DirectBanAllowed(t ruleReader) error {
	r, e := t.Rule("", true)
	if e != nil {
		return e
	}
	if r.Profile != "default" {
		return domain.ErrForbidden
	}
	return nil
}

func (s AccountsService) SubmitUsers(t submissionTx, a domain.Operator, app string, c UserCommand) (string, error) {
	if _, ok := lookupAction(c.Action); !ok {
		return "", domain.ErrInvalid
	}
	if e := t.LockOwners(); e != nil {
		return "", e
	}
	if e := s.allowed(t, a, c.Action); e != nil {
		return "", e
	}
	rule, e := t.Rule("", true)
	if e != nil {
		return "", e
	}
	if rule.Profile == "default" || !needsReview(c.Action, len(c.Targets)) {
		return "", s.applyUsersLocked(t, a, app, c)
	}
	if e = validateCommand(c, s.deps.Now()); e != nil {
		return "", e
	}
	if !c.validReviewTargets(a.ID) {
		return "", domain.ErrInvalid
	}
	for _, v := range c.Targets {
		u, err := t.User(v.ID, false)
		if err != nil {
			return "", err
		}
		if v.Epoch != u.Epoch || v.Revision != u.ReviewVersion {
			return "", domain.ErrConflict
		}
	}
	w := newJob(a, domain.WorkReview, domain.Pending, s.deps.Now())
	w.Command = &c
	return w.ID, saveJob(s.deps, t, app, a.ID, "submit", c.Reason, &w)
}

// The static shape is also checked when loading a stored approval. An expired
// ban deadline does not corrupt history, but must be refused at execution.
func (c UserCommand) validShape() bool {
	_, known := lookupAction(c.Action)
	return known && len(c.Targets) >= 1 && len(c.Targets) <= 50 && ValidReason(c.Reason) &&
		(c.Until == 0 || c.Action == "disable" && c.Until > 0)
}

func validateCommand(c UserCommand, now time.Time) error {
	if !c.validShape() || c.Until != 0 && (c.Until <= now.Unix() || c.Until > now.AddDate(1, 0, 0).Unix()) {
		return domain.ErrInvalid
	}
	return nil
}

func (c UserCommand) validReviewTargets(maker string) bool {
	seen := make(map[string]bool, len(c.Targets))
	for _, target := range c.Targets {
		if !canonicalID(target.ID) || target.ID == maker || seen[target.ID] || target.Epoch < 1 || target.Revision < 0 {
			return false
		}
		seen[target.ID] = true
	}
	return true
}
