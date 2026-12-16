package application

import (
	"context"
	"slices"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

// RecoverOperator is a local break-glass operation, never an unauthenticated HTTP API.
// Possession of the deployment's database credential and master key is required.
type OperatorRecoveryApproval struct {
	Role   string
	Reason string
}

func (s RecoveryService) RecoverOperator(ctx context.Context, email, password, secret string) error {
	return s.recoverOperator(ctx, email, password, secret, nil)
}

// RecoverApprovedOperator requires explicit approval of identity AND authority.
// A restored operator role is not used as proof of its current authorization.
func (s RecoveryService) RecoverApprovedOperator(ctx context.Context, email, password, secret string, approval OperatorRecoveryApproval) error {
	if !ValidReason(approval.Reason) || !slices.Contains([]string{"owner", "admin", "auditor"}, approval.Role) {
		return domain.ErrInvalid
	}
	return s.recoverOperator(ctx, email, password, secret, &approval)
}

func (s RecoveryService) recoverOperator(ctx context.Context, email, password, secret string, approval *OperatorRecoveryApproval) error {
	email, e := secure.Normalize("email", email)
	if e != nil || !secure.ValidTOTPSecret(secret) {
		return domain.ErrInvalid
	}
	hash, e := s.deps.HashPassword(ctx, password)
	if e != nil {
		return e
	}
	return s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		operator, e := t.OperatorByEmail(email)
		if e != nil {
			return e
		}
		if operator.Status == domain.Quarantined {
			if approval == nil {
				return domain.ErrConflict
			}
			operator.Status = "active"
		}
		if approval != nil {
			operator.Role = approval.Role
		}
		operator.Password = hash
		operator.TOTP = secret
		operator.TOTPLast = 0
		if e = t.PutOperator(operator); e != nil {
			return e
		}
		if e = t.RevokeOperatorSessions(operator.ID); e != nil {
			return e
		}
		reason := "local credential recovery"
		if approval != nil {
			reason = approval.Reason
		}
		return t.Audit(audit("", "local-recovery", "platform.operator_recovered", operator.ID, reason))
	})
}

// RecoverOperatorPassword is local-only. It cannot select a new authenticator,
// reactivate a disabled identity, change a role, or reset the replay counter.
func (s RecoveryService) RecoverOperatorPassword(ctx context.Context, id, email, password, code, reason string) error {
	email, err := secure.Normalize("email", email)
	if err != nil || id == "" || !ValidReason(reason) || len(code) != 6 {
		return domain.ErrInvalid
	}
	hash, err := s.deps.HashPassword(ctx, password)
	if err != nil {
		return err
	}
	return s.store.Platform(ctx, true, func(t ports.PlatformTx) error {
		operator, e := t.Operator(id, true)
		if e != nil {
			return e
		}
		if operator.Email != email || operator.AppID != "" || operator.Status != "active" || !secure.ValidTOTPSecret(operator.TOTP) {
			return domain.ErrForbidden
		}
		step, ok := secure.VerifyTOTP(operator.TOTP, code, operator.TOTPLast, s.deps.Now())
		if !ok {
			return domain.ErrUnauthenticated
		}
		operator.Password = hash
		operator.TOTPLast = step
		if e = t.PutOperator(operator); e != nil {
			return e
		}
		if e = t.RevokeOperatorSessions(operator.ID); e != nil {
			return e
		}
		return t.Audit(audit("", "local-recovery", "platform.operator_password_recovered", operator.ID, reason))
	})
}
