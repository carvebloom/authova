package application

import (
	"context"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
)

func (s AuthenticationService) Register(ctx context.Context, scope domain.Scope, flow, password, name string) error {
	ctx = resource.WithApp(ctx, scope.ID())
	if len(name) > 200 {
		return domain.ErrInvalid
	}
	var method string
	e := s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		f, err := t.Flow(flow, false)
		if err != nil {
			return err
		}
		method, err = s.registrationMethod(t, f, password)
		return err
	})
	if e != nil {
		return e
	}
	h := ""
	if method == "password" {
		h, e = s.deps.HashPassword(ctx, password)
		if e != nil {
			return e
		}
	}
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.Purpose != "register" || f.Step != "set_password" || f.VerifiedValue == "" {
			return domain.ErrForbidden
		}
		a, e := t.App()
		if e != nil {
			return e
		}
		if a.Status != "active" {
			return domain.ErrForbidden
		}
		currentMethod, e := s.registrationMethod(t, f, password)
		if e != nil {
			return e
		}
		if currentMethod != method {
			return domain.ErrConflict
		}
		f.Registered = true
		f.PrimaryMethod = method
		if method == "email_otp" || method == "phone_otp" {
			f.LoginProofVersion = identifierProofVersion
		}
		u := domain.User{ID: ID(), AppID: scope.ID(), DisplayName: name, Status: "active", Epoch: 1, CreatedAt: s.deps.Now().UTC(), PasswordHash: h}
		if f.VerifiedKind == "email" {
			u.Email = f.VerifiedValue
		} else {
			u.Phone = f.VerifiedValue
		}
		if e = t.CreateUser(u, f.VerifiedKind, s.deps.Digest(scope.ID(), "identifier:"+f.VerifiedKind, f.VerifiedValue)); e != nil {
			return e
		}
		f.UserID = u.ID
		f.AuthEpoch = u.Epoch
		f.Purpose = "authorize"
		f.Step = domain.StepConsent
		client, e := t.Client(f.ClientID)
		if e != nil {
			return e
		}
		if a.RequireMFA || client.System {
			f.Step = domain.StepMFA
		}
		f.VerifiedValue = ""
		if method == "password" {
			f.AMR = append(f.AMR, "pwd")
		}
		if e = t.PutFlow(f); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, scope.ID(), u.ID, "user.register", u.ID))
	})
}
func (s AuthenticationService) ResetPassword(ctx context.Context, scope domain.Scope, flow, password string) error {
	ctx = resource.WithApp(ctx, scope.ID())
	h, e := s.deps.HashPassword(ctx, password)
	if e != nil {
		return e
	}
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.Purpose != "reset_password" || f.Step != "reset_password" || f.VerifiedValue == "" {
			return domain.ErrForbidden
		}
		if e = CheckAuthenticationPolicy(t, f, "password", "reset_password"); e != nil {
			return e
		}
		if e = t.LockOwners(); e != nil {
			return e
		}
		u, e := s.sessions.identifierProofUser(t, scope, f)
		if e != nil {
			return e
		}
		u.PasswordHash = h
		u.ResetRequired = false
		u.Epoch++
		if e = t.PutUser(u); e != nil {
			return e
		}
		if e = t.RevokeSessions(u.ID); e != nil {
			return e
		}
		if e = f.FinishCredential(domain.PurposeResetPassword, domain.StepResetPassword); e != nil {
			return e
		}
		if e = t.PutFlow(f); e != nil {
			return e
		}
		if e = t.Audit(audit(s.deps, scope.ID(), u.ID, "user.password_reset", u.ID)); e != nil {
			return e
		}
		return t.Enqueue(domain.Message{ID: ID(), AppID: scope.ID(), Kind: f.VerifiedKind, Destination: func() string {
			if f.VerifiedKind == "phone" {
				return u.Phone
			}
			return u.Email
		}(), Body: "Your Authova password was reset and existing sessions were revoked.", Created: s.deps.Now().Unix(), Available: s.deps.Now().Unix()})
	})
}
