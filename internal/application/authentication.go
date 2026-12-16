package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/carvebloom/authova/internal/secure"
)

func LiveFlow(f domain.Flow) error { return liveFlowAt(f, time.Now()) }
func (s AuthenticationService) PasswordLogin(ctx context.Context, scope domain.Scope, flow, kind, value, password string) error {
	ctx = resource.WithApp(ctx, scope.ID())
	value, e := secure.Normalize(kind, value)
	if e != nil {
		return domain.ErrUnauthenticated
	}
	var u domain.User
	e = s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		f, err := t.Flow(flow, false)
		if err != nil {
			return err
		}
		if err = s.deps.LiveFlow(f); err != nil {
			return err
		}
		if err = CheckAuthenticationPolicy(t, f, "password", "login"); err != nil {
			return err
		}
		u, e = t.FindUser(kind, s.deps.Digest(scope.ID(), "identifier:"+kind, value))
		return e
	})
	if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return e
	}
	if e2 := s.deps.CheckPassword(ctx, password, u.PasswordHash); e2 != nil {
		if errors.Is(e2, domain.ErrUnauthenticated) {
			// Never persist the submitted identifier or credentials. Audit failure cannot allow a login.
			if err := s.store.App(ctx, scope, true, func(tx ports.AppTx) error { return tx.Audit(audit(scope.ID(), u.ID, "login.password_failed", u.ID)) }); err != nil {
				slog.WarnContext(ctx, "password failure audit not recorded", "event", "audit.write_failed")
			}
		}
		return e2
	}
	if e != nil {
		return domain.ErrUnauthenticated
	}
	hash := u.PasswordHash
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.Step != "choose_method" && f.Step != "password" {
			return domain.ErrConflict
		}
		if e = CheckAuthenticationPolicy(t, f, "password", "login"); e != nil {
			return e
		}
		f.PrimaryMethod = "password"
		current, e := s.sessions.identifierProofUser(t, scope, domain.Flow{UserID: u.ID, AuthEpoch: u.Epoch, VerifiedKind: kind, VerifiedValue: value})
		if e != nil {
			return e
		}
		if current.Status != "active" || current.ResetRequired || current.PasswordHash != hash {
			return domain.ErrUnauthenticated
		}
		a, e := t.App()
		if e != nil {
			return e
		}
		if a.Status != "active" {
			return domain.ErrForbidden
		}
		f.UserID = u.ID
		f.AuthEpoch = current.Epoch
		f.AuthTime = s.deps.Now().Unix()
		f.AMR = []string{"pwd"}
		f.Step = domain.StepConsent
		client, e := t.Client(f.ClientID)
		if e != nil {
			return e
		}
		if current.TOTPSecret != "" || a.RequireMFA || client.System {
			f.Step = domain.StepMFA
		}
		if e = t.PutFlow(f); e != nil {
			return e
		}
		if e = t.Audit(audit(scope.ID(), u.ID, "user.authenticate", u.ID)); e != nil {
			return e
		}
		return t.Audit(audit(scope.ID(), u.ID, "login.password_ok", u.ID))
	})
}
