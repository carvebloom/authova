package application

import (
	"context"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

// RecoverQuarantinedUser requires an out-of-band identity/contact check by the
// deployment owner. It destroys all restored login bindings before installing
// new credentials. Other users remain quarantined, including formerly disabled
// users whose post-backup ban status cannot be established from the old dump.
func (s RecoveryService) RecoverQuarantinedUser(ctx context.Context, scope domain.Scope, id, kind, value, password, role, reason string) error {
	if !ValidReason(reason) || (role != "" && role != "owner" && role != "admin" && role != "auditor") {
		return domain.ErrInvalid
	}
	value, err := secure.Normalize(kind, value)
	if err != nil {
		return domain.ErrInvalid
	}
	hash, err := s.deps.HashPassword(ctx, password)
	if err != nil {
		return err
	}
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		if e := t.LockOwners(); e != nil {
			return e
		}
		a, e := t.App()
		if e != nil {
			return e
		}
		complete, e := recoveryComplete(t, a)
		if e != nil {
			return e
		}
		if a.Status != domain.Quarantined || !complete {
			return domain.ErrConflict
		}
		u, e := t.User(id, true)
		if e != nil {
			return e
		}
		if u.Status != domain.Quarantined {
			return domain.ErrConflict
		}
		if e = t.EraseIdentifiers(u.ID); e != nil {
			return e
		}
		if e = t.EraseUserPasskeys(u.ID); e != nil {
			return e
		}
		if e = t.RevokeSessions(u.ID); e != nil {
			return e
		}
		u.Email = ""
		u.Phone = ""
		if kind == "email" {
			u.Email = value
		} else {
			u.Phone = value
		}
		u.PasswordHash = hash
		u.ResetRequired = false
		u.TOTPSecret = ""
		u.TOTPLast = 0
		u.RecoveryDigests = nil
		u.Epoch++
		u.Status = "active"
		if e = t.PutUser(u); e != nil {
			return e
		}
		if e = t.ReplaceIdentifier(u.ID, kind, s.deps.Digest(scope.ID(), "identifier:"+kind, ""), s.deps.Digest(scope.ID(), "identifier:"+kind, value)); e != nil {
			return e
		}
		if e = t.SetAdminRole(u.ID, role); e != nil {
			return e
		}
		return t.Audit(audit(scope.ID(), "local-recovery", "user.recovery_approved", u.ID, reason))
	})
}

// ReleaseRecoveredApp only changes the recovery fence into a suspended App.
// The platform operator must separately review configuration and activate it.
func (s RecoveryService) ReleaseRecoveredApp(ctx context.Context, scope domain.Scope, reason string) error {
	if !ValidReason(reason) {
		return domain.ErrInvalid
	}
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		if e := t.LockOwners(); e != nil {
			return e
		}
		a, e := t.App()
		if e != nil {
			return e
		}
		complete, e := recoveryComplete(t, a)
		if e != nil {
			return e
		}
		if a.Status != domain.Quarantined || !complete {
			return domain.ErrConflict
		}
		a.Status = "suspended"
		a.Version++
		if e = t.UpdateAppConfig(a); e != nil {
			return e
		}
		return t.Audit(audit(scope.ID(), "local-recovery", "app.recovery_released", a.ID, reason))
	})
}
