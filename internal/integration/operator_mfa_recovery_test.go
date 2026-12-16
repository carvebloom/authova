package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func TestOperatorMFARecovery(t *testing.T) {
	organizationDatabases(t, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		actor, e := f.service.Platform().Operator(ctx, f.operatorToken, false)
		if e != nil {
			t.Fatal("fixture operator")
		}
		// Advance only the synthetic service clock, never the host clock.
		now := time.Now().Add(time.Minute)
		service, e := application.New(f.store, f.service.Vault, f.server.URL, false, 1, application.WithClock(func() time.Time { return now }))
		if e != nil {
			t.Fatal("service")
		}
		defer service.UpstreamClient.CloseIdleConnections()
		code := secure.TOTP(f.operatorTOTP, now.Unix()/30)
		newPassword := "owned fixture recovery " + application.ID()
		recoverPassword := func(email, otp string) error {
			return service.Recovery().RecoverOperatorPassword(ctx, actor.ID, email, newPassword, otp, "owned test only")
		}
		if !errors.Is(recoverPassword("other@example.test", code), domain.ErrForbidden) {
			t.Fatal("wrong account accepted")
		}
		if !errors.Is(recoverPassword(f.operatorEmail, "------"), domain.ErrUnauthenticated) {
			t.Fatal("invalid MFA accepted")
		}
		if _, e = f.service.Platform().Operator(ctx, f.operatorToken, false); e != nil {
			t.Fatal("session lost after refusal")
		}
		if e = recoverPassword(f.operatorEmail, code); e != nil {
			t.Fatal(fixtureFailure("RECOVER", e))
		}
		if !errors.Is(recoverPassword(f.operatorEmail, code), domain.ErrUnauthenticated) {
			t.Fatal("MFA reused")
		}
		if _, e = f.service.Platform().Operator(ctx, f.operatorToken, false); e == nil {
			t.Fatal("operator session not revoked")
		}
		if e = f.store.Platform(ctx, false, func(tx ports.PlatformTx) error {
			after, e := tx.Operator(actor.ID, false)
			if e != nil {
				return e
			}
			if after.Role != actor.Role || after.Status != actor.Status || after.TOTP != f.operatorTOTP || after.TOTPLast != now.Unix()/30 {
				return domain.ErrConflict
			}
			return nil
		}); e != nil {
			t.Fatal("MFA or operator state mismatch")
		}
		now = now.Add(time.Minute)
		next := secure.TOTP(f.operatorTOTP, now.Unix()/30)
		if _, _, _, e = service.Platform().LoginOperator(ctx, f.operatorEmail, password, next); e == nil {
			t.Fatal("old password accepted")
		}
		if _, _, _, e = service.Platform().LoginOperator(ctx, f.operatorEmail, newPassword, next); e != nil {
			t.Fatal("recovery login failed")
		}
	})
}
