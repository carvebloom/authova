package application

import (
	"context"
	"errors"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func (s AuthenticationService) RequestChallenge(ctx context.Context, scope domain.Scope, flow, purpose, kind, value string, deliveryConfigured bool) (id string, err error) {
	if !deliveryConfigured {
		return "", domain.ErrUnavailable
	}
	if purpose != "register" && purpose != "login" && purpose != "reset_password" && purpose != "change_identifier" {
		return "", domain.ErrInvalid
	}
	value, e := secure.Normalize(kind, value)
	if e != nil {
		return "", domain.ErrInvalid
	}
	var admitted domain.ResourceLimits
	err = s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		_, a, e := s.challengeForIssuance(t, flow, kind, purpose, false)
		admitted = a.ResourceLimits()
		return e
	})
	if err != nil {
		return "", err
	}
	if err = s.admitChallenge(ctx, scope.ID(), kind, value, admitted); err != nil {
		return "", err
	}
	id = ID()
	code := secure.OTP()
	now := s.deps.Now()
	err = s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, a, e := s.challengeForIssuance(t, flow, kind, purpose, true)
		if e != nil {
			return e
		}
		// A concurrent budget change requires fresh admission; do not send under
		// a stale, more permissive policy or repeat a counter operation in a lock.
		if a.ResourceLimits() != admitted {
			return domain.ErrConflict
		}
		// Bind login and reset proofs before a contact can change owner.
		// Unknown users remain unbound even if the identifier is registered later.
		if purpose == "reset_password" || purpose == "login" {
			f.UserID, f.AuthEpoch = "", 0
			u, err := t.FindUser(kind, s.deps.Digest(scope.ID(), "identifier:"+kind, value))
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if err == nil && u.Status == "active" {
				f.UserID, f.AuthEpoch = u.ID, u.Epoch
			}
		}
		f.LoginProofVersion = 0
		if purpose == "login" {
			f.LoginProofVersion = identifierProofVersion
		}
		f.ChallengeID = id
		if purpose == "change_identifier" && (f.UserID == "" || f.AuthTime < s.deps.Now().Add(-10*time.Minute).Unix()) {
			return domain.ErrForbidden
		}
		f.Step = domain.StepVerifyIdentifier
		f.Purpose = domain.FlowPurpose(purpose)
		f.VerifiedKind = ""
		f.VerifiedValue = ""
		c := domain.Challenge{ID: id, FlowID: flow, Kind: kind, Destination: value, Purpose: purpose, Digest: s.deps.Digest(scope.ID(), "otp:"+id, code), Expires: now.Add(5 * time.Minute).Unix()}
		if e = t.PutChallenge(c); e != nil {
			return e
		}
		if e = t.PutFlow(f); e != nil {
			return e
		}
		return t.Enqueue(domain.Message{ID: ID(), AppID: scope.ID(), Kind: kind, Destination: value, Body: "Authova verification code: " + code + ". Expires in 5 minutes. Never share this code.", Created: now.Unix(), Available: now.Unix(), Expires: c.Expires})
	})
	return
}
func (s AuthenticationService) VerifyChallenge(ctx context.Context, scope domain.Scope, flow, id, code string) error {
	var outcome error
	err := s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		c, e := t.Challenge(id, true)
		if e != nil {
			return e
		}
		if f.ChallengeID != id || c.FlowID != flow || c.Purpose != string(f.Purpose) || f.Step != "verify_identifier" || c.Used || c.Expires <= s.deps.Now().Unix() || c.Attempts >= 5 {
			return domain.ErrUnauthenticated
		}
		if e = challengePolicy(t, f, c.Kind, c.Purpose); e != nil {
			return e
		}
		c.Attempts++
		if !secure.Equal(c.Digest, s.deps.Digest(scope.ID(), "otp:"+id, code)) {
			outcome = domain.ErrUnauthenticated
			return t.PutChallenge(c)
		}
		c.Used = true
		if e = t.PutChallenge(c); e != nil {
			return e
		}
		f.VerifiedKind, f.VerifiedValue = c.Kind, c.Destination
		if c.Purpose == "login" {
			f.PrimaryMethod = c.Kind + "_otp"
		}
		if f.Purpose != "change_identifier" {
			f.AMR = []string{"otp"}
			f.AuthTime = s.deps.Now().Unix()
		}
		switch f.Purpose {
		case "change_identifier":
			f.Step = domain.StepBindIdentifier
		case "register":
			f.Step = domain.StepSetPassword
		case "reset_password":
			if _, err := s.sessions.identifierProofUser(t, scope, f); err != nil {
				return err
			}
			f.Step = domain.StepResetPassword
		case "login":
			if f.LoginProofVersion != identifierProofVersion {
				return domain.ErrUnauthenticated
			}
			u, e := s.sessions.identifierProofUser(t, scope, f)
			if errors.Is(e, domain.ErrUnauthenticated) {
				// Commit one-use consumption even when the original identity vanished.
				outcome = domain.ErrUnauthenticated
				return nil
			}
			if e != nil {
				return e
			}
			f.UserID = u.ID
			f.AuthEpoch = u.Epoch
			f.Step = domain.StepConsent
			a, e := t.App()
			if e != nil {
				return e
			}
			client, e := t.Client(f.ClientID)
			if e != nil {
				return e
			}
			if u.TOTPSecret != "" || a.RequireMFA || client.System {
				f.Step = domain.StepMFA
			}
		}
		return t.PutFlow(f)
	})
	if err != nil {
		return err
	}
	return outcome
}
