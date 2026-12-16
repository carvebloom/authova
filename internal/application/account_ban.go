package application

import (
	"errors"
	"github.com/carvebloom/authova/internal/domain"
)

func (s AccountsService) DisableUser(t userChange, actor, app, id string, reasons ...string) error {
	return s.ban(t, actor, app, id, 0, reasons...)
}
func (s AccountsService) ban(t userChange, actor, app, id string, until int64, reasons ...string) error {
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
	return t.Audit(audit(app, actor, "user.disable", id, reasons...))
}
