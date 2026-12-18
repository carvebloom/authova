package application

import (
	"errors"

	"github.com/carvebloom/authova/internal/domain"
)

// Policy checks need the current time and the caller's transaction, never a
// password hasher or a store that could open a second transaction.
type accountPolicy struct{ clock clock }

type actionRule struct {
	name           string
	limitedProfile string
	reviewSingle   bool
}

// Order is part of the console contract. Strict mode reviews every bulk action.
var accountActions = [...]actionRule{
	{name: "disable", limitedProfile: "security", reviewSingle: true},
	{name: "enable", reviewSingle: true},
	{name: "flag", limitedProfile: "security"},
	{name: "clear_flag", limitedProfile: "security", reviewSingle: true},
	{name: "appeal", limitedProfile: "support"},
	{name: "reject_appeal", limitedProfile: "support"},
	{name: "signout", limitedProfile: "security"},
	{name: "reset_password", reviewSingle: true},
}

func lookupAction(action string) (actionRule, bool) {
	for _, r := range accountActions {
		if r.name == action {
			return r, true
		}
	}
	return actionRule{}, false
}

func permits(profile, action string) error {
	if profile == "default" && (action == "work" || action == "management") {
		return nil
	}
	r, ok := lookupAction(action)
	if ok && (profile == "default" || r.limitedProfile != "" && profile == r.limitedProfile) {
		return nil
	}
	return domain.ErrForbidden
}

func needsReview(action string, count int) bool {
	r, ok := lookupAction(action)
	return ok && (r.reviewSingle || count > 1)
}

// Profiles can only narrow an active app admin's privileges. Expiry never
// restores broader rights. Platform support and app owners have separate roles.
func (s accountPolicy) allowed(t ruleReader, a domain.Operator, action string) error {
	p, err := s.effectiveProfile(t, a)
	if err != nil {
		return err
	}
	return permits(p, action)
}
func (s accountPolicy) effectiveProfile(t ruleReader, a domain.Operator) (string, error) {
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
	if r.Expires != 0 && r.Expires <= s.clock.Now().Unix() {
		return "readonly", nil
	}
	return r.Profile, nil
}

func (s accountPolicy) makerAllowed(t managerReader, app string, w job, action string) error {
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
