package application

import (
	"errors"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func (s *Service) DisableUser(t ports.AppTx, actor, app, id string, reasons ...string) error {
	return s.ban(t, actor, app, id, 0, reasons...)
}
func (s *Service) ban(t ports.AppTx, actor, app, id string, until int64, reasons ...string) error {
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
	u.Status = "disabled"
	u.BanUntil = until
	u.Appeal = ""
	u.Epoch++
	if e = t.PutUser(u); e != nil {
		return e
	}
	if e = t.RevokeSessions(id); e != nil {
		return e
	}
	return t.Audit(audit(app, actor, "user.disable", id, reasons...))
}
