package application

import (
	"errors"

	"github.com/carvebloom/authova/internal/domain"
)

func (s AccountsService) DisableUser(t userChange, actor, app, id string, reasons ...string) error {
	if e := ProtectOrganizationOwner(t, id); e != nil {
		return e
	}
	if e := t.LockOwners(); e != nil {
		return e
	}
	u, e := t.User(id, true)
	if e != nil {
		return e
	}
	return disableLocked(s.deps, t, actor, app, u, 0, reasons...)
}

// The caller holds both owner and user locks and has protected organization ownership.
func disableLocked(source clock, t lockedUserChange, actor, app string, u domain.User, until int64, reasons ...string) error {
	id := u.ID
	if u.Status != "active" {
		return domain.ErrConflict
	}
	role, e := t.AdminRole(id)
	if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return e
	}
	if role == "owner" {
		n, e := t.CountOwners()
		if e != nil {
			return e
		}
		if n <= 1 {
			return domain.ErrConflict
		}
	}
	if e = u.ChangeBan(true, until, u.Epoch); e != nil {
		return e
	}
	if e = t.PutUser(u); e != nil {
		return e
	}
	if e = t.RevokeSessions(id); e != nil {
		return e
	}
	return t.Audit(audit(source, app, actor, "user.disable", id, reasons...))
}

func (s AccountsService) EnableUser(t userChange, actor, app, id string, epoch int64, reason string) (domain.User, error) {
	if !ValidReason(reason) {
		return domain.User{}, domain.ErrInvalid
	}
	if e := t.LockOwners(); e != nil {
		return domain.User{}, e
	}
	u, e := t.User(id, true)
	if e != nil {
		return u, e
	}
	return enableLocked(s.deps, t, actor, app, u, epoch, reason)
}

// Use the already locked version, including the one checked by the expiry job.
func enableLocked(source clock, t lockedUserChange, actor, app string, u domain.User, epoch int64, reason string) (domain.User, error) {
	if err := u.ChangeBan(false, 0, epoch); err != nil {
		return u, err
	}
	if err := t.PutUser(u); err != nil {
		return u, err
	}
	if err := t.RevokeSessions(u.ID); err != nil {
		return u, err
	}
	return u, t.Audit(audit(source, app, actor, "user.enable", u.ID, reason))
}
