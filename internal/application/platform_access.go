package application

import (
	"context"
	"errors"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
	"strings"
	"time"
)

func (s *Service) Bootstrap(ctx context.Context, email, password, totp string) error {
	email, e := secure.Normalize("email", email)
	if e != nil {
		return domain.ErrInvalid
	}
	if !secure.ValidTOTPSecret(totp) {
		return domain.ErrInvalid
	}
	h, e := s.HashPassword(ctx, password)
	if e != nil {
		return e
	}
	return s.Store.Platform(ctx, true, func(t ports.PlatformTx) error {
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
		return t.Audit(audit("", o.ID, "platform.bootstrap", o.ID))
	})
}
func (s *Service) LoginOperator(ctx context.Context, email, password, code string) (token string, o domain.Operator, expires time.Time, err error) {
	email, e := secure.Normalize("email", email)
	if e != nil {
		email = "invalid"
	}
	err = s.Store.Platform(ctx, false, func(t ports.PlatformTx) error { o, e = t.OperatorByEmail(email); return e })
	h := o.Password
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", o, expires, err
	}
	if e = s.CheckPassword(ctx, password, h); e != nil {
		return "", domain.Operator{}, expires, e
	}
	if err != nil {
		return "", domain.Operator{}, expires, domain.ErrUnauthenticated
	}
	token = secure.Random(32)
	expires = s.Now().Add(8 * time.Hour).UTC()
	err = s.Store.Platform(ctx, true, func(t ports.PlatformTx) error {
		current, e := t.Operator(o.ID, true)
		if e != nil {
			return e
		}
		if current.Status != "active" || current.Password != h {
			return domain.ErrUnauthenticated
		}
		step, ok := secure.VerifyTOTP(current.TOTP, code, current.TOTPLast, s.Now())
		if !ok {
			return domain.ErrUnauthenticated
		}
		current.TOTPLast = step
		if e = t.PutOperator(current); e != nil {
			return e
		}
		o = current
		if e = t.PutManagementSession(domain.ManagementSession{Digest: s.Vault.Digest("management-token", token), OperatorID: o.ID, Created: s.Now().Unix(), Expires: expires.Unix(), MFATime: s.Now().Unix()}); e != nil {
			return e
		}
		return t.Audit(audit("", o.ID, "platform.login", o.ID))
	})
	return
}
func (s *Service) Operator(ctx context.Context, token string, write bool) (o domain.Operator, err error) {
	if strings.Count(token, ".") == 2 {
		return s.JWTManager(ctx, token, write)
	}
	if token == "" {
		return o, domain.ErrUnauthenticated
	}
	err = s.Store.Platform(ctx, write, func(t ports.PlatformTx) error {
		m, e := t.ManagementSession(s.Vault.Digest("management-token", token))
		if e != nil {
			if errors.Is(e, domain.ErrNotFound) {
				return domain.ErrUnauthenticated
			}
			return e
		}
		if m.Revoked || m.Expires <= s.Now().Unix() || (write && m.MFATime < s.Now().Add(-10*time.Minute).Unix()) {
			return domain.ErrUnauthenticated
		}
		o, e = t.Operator(m.OperatorID, write)
		if e != nil {
			return e
		}
		if o.Status != "active" {
			return domain.ErrForbidden
		}
		if write && o.Role == "auditor" {
			return domain.ErrForbidden
		}
		return nil
	})
	return
}
func (s *Service) LogoutOperator(ctx context.Context, token string) error {
	return s.Store.Platform(ctx, true, func(t ports.PlatformTx) error {
		m, e := t.ManagementSession(s.Vault.Digest("management-token", token))
		if e != nil {
			return e
		}
		m.Revoked = true
		if e = t.PutManagementSession(m); e != nil {
			return e
		}
		return t.Audit(audit("", m.OperatorID, "platform.logout", m.OperatorID))
	})
}
