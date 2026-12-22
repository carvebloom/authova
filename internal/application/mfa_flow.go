package application

import (
	"context"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func (s AuthenticationService) VerifyMFA(ctx context.Context, scope domain.Scope, flow, code string) error {
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.Step != "mfa" || f.UserID == "" {
			return domain.ErrConflict
		}
		u, e := authenticatedFlowUser(t, f, true)
		if e != nil {
			return e
		}
		if u.Status != "active" || u.TOTPSecret == "" {
			return domain.ErrForbidden
		}
		step, ok := secure.VerifyTOTP(u.TOTPSecret, code, u.TOTPLast, s.deps.Now())
		if !ok {
			return domain.ErrUnauthenticated
		}
		u.TOTPLast = step
		if e = t.PutUser(u); e != nil {
			return e
		}
		f.MFATime = s.deps.Now().Unix()
		f.AMR = append(f.AMR, "otp")
		f.Step = domain.StepConsent
		if e = t.PutFlow(f); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, scope.ID(), u.ID, "user.mfa", u.ID))
	})
}
func (s AuthenticationService) EnrollMFA(ctx context.Context, scope domain.Scope, flow string) (secret string, err error) {
	secret = secure.NewTOTP()
	err = s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.UserID == "" || f.AuthTime < s.deps.Now().Add(-10*time.Minute).Unix() || f.Step != "mfa" {
			return domain.ErrForbidden
		}
		u, e := authenticatedFlowUser(t, f, true)
		if e != nil {
			return e
		}
		if u.TOTPSecret != "" {
			return domain.ErrConflict
		}
		f.PendingTOTP = secret
		return t.PutFlow(f)
	})
	return
}
func (s AuthenticationService) ConfirmMFA(ctx context.Context, scope domain.Scope, flow, code string) (codes []string, err error) {
	err = s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.PendingTOTP == "" || f.Step != "mfa" || f.AuthTime < s.deps.Now().Add(-10*time.Minute).Unix() {
			return domain.ErrForbidden
		}
		u, e := authenticatedFlowUser(t, f, true)
		if e != nil {
			return e
		}
		if u.TOTPSecret != "" {
			return domain.ErrConflict
		}
		step, ok := secure.VerifyTOTP(f.PendingTOTP, code, 0, s.deps.Now())
		if !ok {
			return domain.ErrUnauthenticated
		}
		u.Epoch++
		if e = t.RevokeSessions(u.ID); e != nil {
			return e
		}

		u.TOTPSecret = f.PendingTOTP
		u.TOTPLast = step
		f.PendingTOTP = ""
		f.AuthEpoch = u.Epoch
		f.MFATime = s.deps.Now().Unix()
		f.Step = domain.StepConsent
		f.AMR = append(f.AMR, "otp")
		if e = t.PutUser(u); e != nil {
			return e
		}
		if e = t.PutFlow(f); e != nil {
			return e
		}
		if e = t.Audit(audit(s.deps, scope.ID(), u.ID, "user.mfa_enroll", u.ID)); e != nil {
			return e
		}
		codes, e = s.NewRecoveryCodes(t, scope.ID(), u.ID)
		return e
	})

	return codes, err
}

// authenticatedFlowUser binds a pending proof to the current credential epoch.
// Legacy pending proofs without an epoch fail closed and must restart login.
func authenticatedFlowUser(t userReader, f domain.Flow, lock bool) (domain.User, error) {
	u, err := t.User(f.UserID, lock)
	if err != nil {
		return u, err
	}
	if u.Status != "active" || f.AuthEpoch == 0 || f.AuthEpoch != u.Epoch || f.AuthTime == 0 {
		return u, domain.ErrUnauthenticated
	}
	return u, nil
}
