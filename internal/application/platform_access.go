package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func (s PlatformService) Bootstrap(ctx context.Context, email, password, totp string) error {
	email, e := secure.Normalize("email", email)
	if e != nil {
		return domain.ErrInvalid
	}
	if !secure.ValidTOTPSecret(totp) {
		return domain.ErrInvalid
	}
	h, e := s.deps.HashPassword(ctx, password)
	if e != nil {
		return e
	}
	return s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		n, e := t.CountOperators()
		if e != nil {
			return e
		}
		if n != 0 {
			return domain.ErrConflict
		}
		o := domain.Operator{ID: ID(), Email: email, Role: "owner", Status: "active", Password: h, TOTP: totp}
		if e = t.PutOperator(o); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, "", o.ID, "platform.bootstrap", o.ID))
	})
}
func (s PlatformService) LoginOperator(ctx context.Context, email, password, code string) (token string, o domain.Operator, expires time.Time, err error) {
	email, e := secure.Normalize("email", email)
	if e != nil {
		email = "invalid"
	}
	err = s.store.Platform(ctx, false, func(t ports.PlatformTx) error { o, e = t.OperatorByEmail(email); return e })
	h := o.Password
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", o, expires, err
	}
	if e = s.deps.CheckPassword(ctx, password, h); e != nil {
		return "", domain.Operator{}, expires, e
	}
	if err != nil {
		return "", domain.Operator{}, expires, domain.ErrUnauthenticated
	}
	token = secure.Random(32)
	expires = s.deps.Now().Add(8 * time.Hour).UTC()
	err = s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		current, e := t.Operator(o.ID, true)
		if e != nil {
			return e
		}
		if current.Status != "active" || current.Password != h {
			return domain.ErrUnauthenticated
		}
		step, ok := secure.VerifyTOTP(current.TOTP, code, current.TOTPLast, s.deps.Now())
		if !ok {
			return domain.ErrUnauthenticated
		}
		current.TOTPLast = step
		if e = t.PutOperator(current); e != nil {
			return e
		}
		o = current
		if e = t.PutManagementSession(domain.ManagementSession{Digest: s.vault.Digest("management-token", token), OperatorID: o.ID, Created: s.deps.Now().Unix(), Expires: expires.Unix(), MFATime: s.deps.Now().Unix()}); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, "", o.ID, "platform.login", o.ID))
	})
	return
}
func (s PlatformService) Operator(ctx context.Context, token string, write bool) (o domain.Operator, err error) {
	if strings.Count(token, ".") == 2 {
		actor, err := s.deps.JWTManager(ctx, token, write)
		if err != nil {
			return domain.Operator{}, err
		}
		return actor, (ManagementAccess{Write: write}).authorize(actor)
	}
	if token == "" {
		return o, domain.ErrUnauthenticated
	}
	// Admission reads one snapshot. The actual mutation locks and revalidates both records.
	err = s.store.Platform(ctx, false, func(t ports.PlatformTx) error {
		m, e := t.ManagementSession(s.vault.Digest("management-token", token))
		if e != nil {
			if errors.Is(e, domain.ErrNotFound) {
				return domain.ErrUnauthenticated
			}
			return e
		}
		if !m.ActiveForOperator(m.OperatorID, s.deps.Now(), write) {
			return domain.ErrUnauthenticated
		}
		o, e = t.Operator(m.OperatorID, false)
		if e != nil {
			return e
		}
		if o.Status != "active" || o.AppID != "" || o.ID != m.OperatorID {
			return domain.ErrForbidden
		}
		return (ManagementAccess{Write: write}).authorize(o)
	})
	return
}
func (s PlatformService) LogoutOperator(ctx context.Context, token string) error {
	return s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		m, e := t.ManagementSession(s.vault.Digest("management-token", token))
		if e != nil {
			return e
		}
		m.Revoked = true
		if e = t.PutManagementSession(m); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, "", m.OperatorID, "platform.logout", m.OperatorID))
	})
}

type platformWriteReader interface {
	Operator(string, bool) (domain.Operator, error)
	ManagementSession(string) (domain.ManagementSession, error)
}

// RequireWriter must be called inside the mutation transaction. Lock the actor
// before the session, matching the order used by bulk session revocation.
func (s PlatformService) RequireWriter(t platformWriteReader, token, actorID string) (domain.Operator, error) {
	if token == "" || strings.Count(token, ".") == 2 {
		return domain.Operator{}, domain.ErrForbidden
	}
	current, err := t.Operator(actorID, true)
	if err != nil {
		return domain.Operator{}, err
	}
	if current.ID != actorID || current.AppID != "" || !CanManageAppSecurity(current) {
		return domain.Operator{}, domain.ErrForbidden
	}
	m, err := t.ManagementSession(s.vault.Digest("management-token", token))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Operator{}, domain.ErrUnauthenticated
	}
	if err != nil {
		return domain.Operator{}, err
	}
	if !m.ActiveForOperator(actorID, s.deps.Now(), true) {
		return domain.Operator{}, domain.ErrUnauthenticated
	}
	return current, nil
}
