package application

import (
	"context"
	"errors"
	"slices"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

// SetOperatorPassword changes only the password, leaving the target's MFA intact.
// A platform admin can change their own password; an owner can reset another
// platform operator's password. Both must prove their own current password.
func (s PlatformService) SetOperatorPassword(ctx context.Context, token, id, currentPassword, password, reason string) error {
	if !ValidReason(reason) || id == "" || currentPassword == "" {
		return domain.ErrInvalid
	}
	actor, err := s.Operator(ctx, token, true)
	if err != nil {
		return err
	}
	if actor.AppID != "" || (actor.Role != "owner" && actor.Role != "admin") || (actor.ID != id && actor.Role != "owner") {
		return domain.ErrForbidden
	}
	if err = s.deps.CheckPassword(ctx, currentPassword, actor.Password); err != nil {
		if errors.Is(err, domain.ErrUnauthenticated) {
			return domain.ErrForbidden
		}
		return err
	}
	hash, err := s.deps.HashPassword(ctx, password)
	if err != nil {
		return err
	}
	return s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		// Use the same serialization lock as role changes. Recheck after KDF so
		// a concurrent password/role change cannot authorize with stale proof.
		if _, err := t.CountOperators(); err != nil {
			return err
		}
		current, err := s.RequireWriter(t, token, actor.ID)
		if err != nil {
			return err
		}
		if current.Password != actor.Password || (id != current.ID && current.Role != "owner") {
			return domain.ErrForbidden
		}
		target := current
		if id != current.ID {
			target, err = t.Operator(id, true)
			if err != nil {
				return err
			}
		}
		if target.AppID != "" {
			return domain.ErrForbidden
		}
		if target.Status == domain.Quarantined {
			return domain.ErrConflict
		}
		target.Password = hash
		if err = t.PutOperator(target); err != nil {
			return err
		}
		if err = t.RevokeOperatorSessions(id); err != nil {
			return err
		}
		return t.Audit(audit(s.deps, "", actor.ID, "platform.operator_password_change", id, reason))
	})
}

func (s PlatformService) CreateOperator(ctx context.Context, token, email, password, role string) (operator domain.Operator, secret string, err error) {
	actor, e := s.Operator(ctx, token, true)
	if e != nil {
		return operator, "", e
	}
	if actor.AppID != "" || actor.Role != "owner" {
		return operator, "", domain.ErrForbidden
	}
	email, e = secure.Normalize("email", email)
	if e != nil || !domain.ManagerRole(role).Valid() {
		return operator, "", domain.ErrInvalid
	}
	hash, e := s.deps.HashPassword(ctx, password)
	if e != nil {
		return operator, "", e
	}
	secret = secure.NewTOTP()
	operator = domain.Operator{ID: ID(), Email: email, Role: role, Status: "active", Password: hash, TOTP: secret}
	err = s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		current, e := s.RequireWriter(t, token, actor.ID)
		if e != nil {
			return e
		}
		if current.Role != "owner" {
			return domain.ErrForbidden
		}
		if e = t.PutOperator(operator); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, "", actor.ID, "platform.operator_create", operator.ID))
	})
	return
}
func (s PlatformService) SetOperator(ctx context.Context, token, id, role, status string, reasons ...string) error {
	actor, e := s.Operator(ctx, token, true)
	if e != nil {
		return e
	}
	if actor.AppID != "" || actor.Role != "owner" {
		return domain.ErrForbidden
	}
	if !domain.ManagerRole(role).Valid() || !slices.Contains([]string{"active", "disabled"}, status) {
		return domain.ErrInvalid
	}
	return s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		if _, e := t.CountOperators(); e != nil {
			return e
		}
		current, e := s.RequireWriter(t, token, actor.ID)
		if e != nil {
			return e
		}
		if current.Role != "owner" {
			return domain.ErrForbidden
		}
		owners, e := t.CountOperatorOwners()
		if e != nil {
			return e
		}

		target, e := t.Operator(id, true)
		if e != nil {
			return e
		}
		if target.Status == domain.Quarantined {
			return domain.ErrConflict
		}
		if target.Role == "owner" && target.Status == "active" && (role != "owner" || status != "active") && owners <= 1 {
			return domain.ErrConflict
		}
		target.Role, target.Status = role, status
		if e = t.PutOperator(target); e != nil {
			return e
		}
		if e = t.RevokeOperatorSessions(id); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, "", actor.ID, "platform.operator_update", id, reasons...))
	})
}

func (s PlatformService) ListOperators(ctx context.Context, cursor string, limit int) (domain.Page[domain.Operator], error) {
	var rows []domain.Operator
	err := s.store.Platform(ctx, false, func(tx ports.PlatformTx) error {
		var e error
		rows, e = tx.OperatorPage(cursor, limit+1)
		return e
	})
	return domain.PageFromRows(rows, limit, func(o domain.Operator) string { return o.ID }), err
}
