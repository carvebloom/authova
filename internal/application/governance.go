package application

import (
	"errors"
	"strings"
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
	return t.Audit(audit(app, a.ID, "policy."+c.Profile, c.Principal, c.Reason))
}

func canonicalID(id string) bool {
	u, e := uuid.Parse(id)
	return e == nil && id == u.String() && u != uuid.Nil
}

// Profiles can only narrow an active app admin's privileges. Expiry never
// restores broader rights. Platform support and app owners have separate roles.
func (s AccountsService) allowed(t ruleReader, a domain.Operator, action string) error {
	p, err := s.effectiveProfile(t, a)
	if err != nil {
		return err
	}
	return permits(p, action)
}
func (s AccountsService) effectiveProfile(t ruleReader, a domain.Operator) (string, error) {
	if a.Role == "owner" || a.Role == "admin" && a.AppID == "" {
		return "default", nil
	}
	if a.Role != "admin" {
		return "readonly", nil
	}
	r, e := t.Rule(a.ID, true)
	if e != nil {
		return "", e
	}
	if r.Expires != 0 && r.Expires <= s.deps.Now().Unix() {
		return "readonly", nil
	}
	return r.Profile, nil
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
	for _, k := range []string{"disable", "enable", "flag", "clear_flag", "appeal", "reject_appeal", "signout", "reset_password"} {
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
func permits(profile, action string) error {
	switch profile {
	case "default":
		return nil
	case "support":
		if action == "appeal" || action == "reject_appeal" {
			return nil
		}
	case "security":
		if action == "flag" || action == "clear_flag" || action == "signout" || action == "disable" {
			return nil
		}
	}
	return domain.ErrForbidden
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
		return "", s.applyUsers(t, a, app, c)
	}
	if e = validateCommand(c, s.deps.Now()); e != nil {
		return "", e
	}
	seen := map[string]bool{}
	for _, v := range c.Targets {
		if !canonicalID(v.ID) || seen[v.ID] || v.ID == a.ID {
			return "", domain.ErrInvalid
		}
		seen[v.ID] = true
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
	return w.ID, saveJob(t, app, a.ID, "submit", c.Reason, &w)
}
func needsReview(action string, count int) bool {
	switch action {
	case "disable", "enable", "reset_password", "clear_flag":
		return true
	case "flag", "appeal", "reject_appeal", "signout":
		return count > 1
	}
	return false
}

func (s AccountsService) makerAllowed(t managerReader, app string, w job, action string) error {
	role, err := t.CurrentManager(w.Maker, w.Platform)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.ErrForbidden
	}
	if err != nil {
		return err
	}
	a := domain.Operator{ID: w.Maker, Role: role}
	if !w.Platform {
		a.AppID = app
	}
	return s.allowed(t, a, action)
}

func validateCommand(c UserCommand, now time.Time) error {
	if len(c.Targets) < 1 || len(c.Targets) > 50 || !ValidReason(c.Reason) || strings.TrimSpace(c.Action) == "" || c.Until != 0 && (c.Action != "disable" || c.Until <= now.Unix() || c.Until > now.AddDate(1, 0, 0).Unix()) {
		return domain.ErrInvalid
	}
	return nil
}
