package application

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func (s SessionsService) Complete(ctx context.Context, scope domain.Scope, flow string) (string, error) {
	return s.complete(ctx, scope, flow, nil)
}

func (s SessionsService) complete(ctx context.Context, scope domain.Scope, flow string, prepare func(ports.AppTx, *domain.Flow) error) (handle string, err error) {
	handle = secure.Random(32)
	err = s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if prepare != nil {
			if e = prepare(t, &f); e != nil {
				return e
			}
		}
		if f.Step != "consent" || f.UserID == "" {
			return domain.ErrForbidden
		}
		if (f.PrimaryMethod == "email_otp" || f.PrimaryMethod == "phone_otp") && f.LoginProofVersion != identifierProofVersion {
			return domain.ErrUnauthenticated
		}
		a, e := t.App()
		if e != nil {
			return e
		}
		if a.Status != "active" {
			return domain.ErrForbidden
		}
		client, e := t.Client(f.ClientID)
		if e != nil {
			return e
		}
		if e = CheckAuthenticationPolicy(t, f, f.PrimaryMethod, "complete"); e != nil {
			return e
		}
		if client.Status != "active" {
			return domain.ErrForbidden
		}
		if _, e = OrganizationProof(t, f.UserID, f.ClientID); e != nil {
			return e
		}
		var approved struct {
			RedirectURI       string
			Scopes, Audiences []string
		}
		if json.Unmarshal(f.Data, &approved) != nil || !slices.Contains(client.RedirectURIs, approved.RedirectURI) {
			return domain.ErrForbidden
		}
		for _, value := range approved.Scopes {
			if !slices.Contains(client.Scopes, value) {
				return domain.ErrForbidden
			}
		}
		for _, value := range approved.Audiences {
			if !slices.Contains(client.Audiences, value) {
				return domain.ErrForbidden
			}
		}

		u, e := authenticatedFlowUser(t, f, true)
		if e != nil {
			return e
		}
		if u.Risk && f.MFATime == 0 {
			rule, e := t.Rule("", false)
			if e != nil {
				return e
			}
			if rule.Profile != "default" {
				return domain.ErrForbidden
			}
		}
		if (a.RequireMFA || client.System || u.TOTPSecret != "") && f.MFATime == 0 {
			return domain.ErrUnauthenticated
		}
		if e = t.Consent(u.ID, f.ClientID, approved.Scopes); e != nil {
			return e
		}

		now := s.deps.Now().UTC()
		device, _ := ctx.Value(deviceKey{}).(string)
		policy := a.EffectiveSessions()
		if policy.Limit > 0 {
			n, err := t.ApplySessionLimit(u.ID, u.Epoch, now.Unix(), policy)
			if err != nil {
				return err
			}
			if n > 0 {
				if err = t.Audit(audit(s.deps, scope.ID(), u.ID, "session.limit", u.ID)); err != nil {
					return err
				}
			}
		}
		network, _ := ctx.Value(peerKey{}).(string)
		session := domain.Session{Network: network, Device: device, ClientID: f.ClientID, ID: ID(), UserID: u.ID, Status: "active", CreatedAt: now, ExpiresAt: now.Add(time.Duration(policy.Hours) * time.Hour), Epoch: u.Epoch, HandleDigest: s.deps.Digest(scope.ID(), "session-handle", handle), AuthTime: f.AuthTime, MFATime: f.MFATime, AMR: f.AMR}
		if e = t.PutSession(session); e != nil {
			return e
		}
		if e = s.agents.CompleteAgentConsent(t, scope, &f, session); e != nil {
			return e
		}
		f.SessionID = session.ID
		f.Completed = true
		f.Step = domain.StepComplete
		f.Purpose = "authorize"
		if e = t.PutFlow(f); e != nil {
			return e
		}
		return t.Audit(audit(s.deps, scope.ID(), u.ID, "session.create", session.ID))
	})
	return
}
func (s SessionsService) AuthenticatedSession(t sessionReader, scope domain.Scope, handle string, recent bool) (session domain.Session, u domain.User, err error) {
	session, err = t.SessionByHandle(s.deps.Digest(scope.ID(), "session-handle", handle))
	if err != nil {
		return
	}
	if session.Status != "active" || session.ExpiresAt.Unix() <= s.deps.Now().Unix() || (recent && session.AuthTime < s.deps.Now().Add(-10*time.Minute).Unix()) {
		err = domain.ErrUnauthenticated
		return
	}
	u, err = t.User(session.UserID, false)
	if err != nil {
		return
	}
	if u.Status != "active" || u.Epoch != session.Epoch {
		err = domain.ErrUnauthenticated
	}
	return
}
