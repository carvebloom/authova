package application

import (
	"errors"
	"slices"
	"strings"

	"github.com/carvebloom/authova/internal/domain"
)

type UserTarget struct {
	ID       string `json:"id"`
	Epoch    int64  `json:"epoch"`
	Revision int64  `json:"revision"`
}
type UserCommand struct {
	Targets []UserTarget `json:"targets"`
	Action  string       `json:"action"`
	Reason  string       `json:"reason"`
	Until   int64        `json:"until"`
}

// applyUsersLocked requires the owner lock held by SubmitUsers or ChangeJob. A stale or
// ineligible target prevents the entire set (including its audits) committing.
func (s AccountsService) applyUsersLocked(t lockedUserChange, actor domain.Operator, app string, c UserCommand) error {
	if actor.Role != "owner" && actor.Role != "admin" {
		return domain.ErrForbidden
	}
	if validateCommand(c, s.deps.Now()) != nil {
		return domain.ErrInvalid
	}
	c.Targets = slices.Clone(c.Targets)
	slices.SortFunc(c.Targets, func(a, b UserTarget) int { return strings.Compare(a.ID, b.ID) })
	t = withOrganizationOwnerState(t, c)
	for i, target := range c.Targets {
		if target.ID == "" || target.Epoch < 1 || i > 0 && c.Targets[i-1].ID == target.ID {
			return domain.ErrInvalid
		}
		u, e := t.User(target.ID, true)
		if e != nil {
			return e
		}
		if u.ID == actor.ID || u.Epoch != target.Epoch || u.ReviewVersion != target.Revision || u.Status != "active" && u.Status != "disabled" {
			return domain.ErrConflict
		}
		if err := applyAccountAction(s.deps, t, actor.ID, app, u, c); err != nil {
			return err
		}
	}
	return nil
}

func applyAccountAction(source clock, t lockedUserChange, actor, app string, u domain.User, c UserCommand) error {
	switch c.Action {
	case "disable":
		if err := ProtectOrganizationOwner(t, u.ID); err != nil {
			return err
		}
		return disableLocked(source, t, actor, app, u, c.Until, c.Reason)
	case "enable":
		_, err := enableLocked(source, t, actor, app, u, u.Epoch, c.Reason)
		return err
	case "flag", "clear_flag":
		if u.Risk == (c.Action == "flag") {
			return domain.ErrConflict
		}
		u.Risk = !u.Risk
	case "appeal", "reject_appeal":
		if u.Status != "disabled" || (u.Appeal == "") != (c.Action == "appeal") {
			return domain.ErrConflict
		}
		u.Appeal = ""
		if c.Action == "appeal" {
			u.Appeal = c.Reason
		}
	case "signout", "reset_password":
		if u.Status != "active" {
			return domain.ErrConflict
		}
		if c.Action == "reset_password" {
			if u.PasswordHash == "" || u.ResetRequired {
				return domain.ErrConflict
			}
			if e := ProtectOrganizationOwner(t, u.ID); e != nil {
				return e
			}
			role, err := t.AdminRole(u.ID)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if role == "owner" {
				return domain.ErrForbidden
			}
			u.ResetRequired = true
		}
		u.Epoch++
		if e := t.RevokeSessions(u.ID); e != nil {
			return e
		}
	default:
		return domain.ErrInvalid
	}
	u.ReviewVersion++
	if e := t.PutUser(u); e != nil {
		return e
	}
	return t.Audit(audit(source, app, actor, "user."+c.Action, u.ID, c.Reason))
}
