package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/federation"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

type federationState struct {
	Connection, StateDigest, Nonce, Verifier, Issuer string
	Used                                             bool
	Version                                          int64
}

func (s AuthenticationService) FederationConnection(ctx context.Context, scope domain.Scope, flow, connection string) (domain.Connection, error) {
	var c domain.Connection
	e := s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		f, err := t.Flow(flow, false)
		if err != nil {
			return err
		}
		if err = s.deps.LiveFlow(f); err != nil {
			return err
		}
		if err = CheckAuthenticationPolicy(t, f, "federated", "login"); err != nil {
			return err
		}
		c, err = t.Connection(connection)
		return err
	})
	return c, e
}
func (s AuthenticationService) BeginFederation(ctx context.Context, scope domain.Scope, flow, state, nonce, verifier string, c domain.Connection) error {
	data, _ := json.Marshal(federationState{Connection: c.ID, StateDigest: s.deps.Digest(scope.ID(), "federation-state", state), Nonce: nonce, Verifier: verifier, Issuer: c.Issuer, Version: c.Version})
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.Step != domain.StepChoose {
			return domain.ErrConflict
		}
		if e = CheckAuthenticationPolicy(t, f, "federated", "login"); e != nil {
			return e
		}
		f.Step = domain.StepFederation
		f.Federation = data
		return t.PutFlow(f)
	})
}

// Consume the state before contacting the upstream. Authentication runs outside
// both transactions. Recheck policy and provider version before binding.
func (s AuthenticationService) FinishFederation(ctx context.Context, scope domain.Scope, flow, cookie, state string, authenticate func(domain.Connection, string, string) (federation.Identity, error)) (subject, clientID string, err error) {
	var fs federationState
	var c domain.Connection
	e := s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.Step != domain.StepFederation || !secure.Equal(f.CookieDigest, s.deps.Digest(scope.ID(), "flow-cookie", cookie)) {
			return domain.ErrForbidden
		}
		if json.Unmarshal(f.Federation, &fs) != nil || fs.Used || !secure.Equal(fs.StateDigest, s.deps.Digest(scope.ID(), "federation-state", state)) {
			return domain.ErrForbidden
		}
		c, e = t.Connection(fs.Connection)
		if e != nil {
			return e
		}
		if c.Status != "active" || c.Issuer != fs.Issuer || c.Version != fs.Version {
			return domain.ErrForbidden
		}
		if e = CheckAuthenticationPolicy(t, f, "federated", "login"); e != nil {
			return e
		}
		fs.Used = true
		f.Federation, _ = json.Marshal(fs)
		return t.PutFlow(f)
	})
	if e != nil {
		return "", "", e
	}
	identity, e := authenticate(c, fs.Nonce, fs.Verifier)
	if e != nil {
		return "", "", e
	}
	return s.applyFederation(ctx, scope, flow, c, identity)
}

func (s AuthenticationService) applyFederation(ctx context.Context, scope domain.Scope, flow string, c domain.Connection, identity federation.Identity) (subject, clientID string, err error) {
	err = s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, e := t.Flow(flow, true)
		if e != nil {
			return e
		}
		if e = s.deps.LiveFlow(f); e != nil {
			return e
		}
		if f.Step != domain.StepFederation {
			return domain.ErrConflict
		}
		a, e := t.App()
		if e != nil {
			return e
		}
		if a.Status != "active" {
			return domain.ErrForbidden
		}
		// Lock user facts before provider config, matching App management writes.
		// The shared config lock protects credential writes without serializing other users.
		checkConfig := func() error {
			current, e := t.ShareConnection(c.ID)
			if e != nil {
				return e
			}
			if current.Status != "active" || current.Version != c.Version {
				return domain.ErrForbidden
			}
			return nil
		}

		if e := CheckAuthenticationPolicy(t, f, "federated", "login"); e != nil {
			return e
		}
		if f.Purpose == "link" {
			return s.linkExternal(t, scope, f, c, identity, checkConfig)
		}
		digest := s.deps.Digest(scope.ID(), "external:"+c.ID, c.Issuer+"\x00"+identity.Subject)
		user, e := t.ExternalUser(c.ID, digest)
		if errors.Is(e, domain.ErrNotFound) {
			u := domain.User{ID: ID(), AppID: scope.ID(), DisplayName: identity.Name, Status: "active", Epoch: 1, CreatedAt: s.deps.Now().UTC()}
			if identity.EmailVerified {
				if v, e := secure.Normalize("email", identity.Email); e == nil {
					u.Email = v
				}
			}
			f.Registered = true
			if e = CheckAuthenticationPolicy(t, f, "federated", "register"); e != nil {
				return e
			}
			if e = t.CreateUser(u, "", ""); e != nil {
				return e
			}
			if e = checkConfig(); e != nil {
				return e
			}
			if e = t.BindExternal(c.ID, digest, u.ID); e != nil {
				return e
			}
			user = u.ID
		} else if e != nil {
			return e
		}
		u, e := t.User(user, true)
		if e != nil {
			return e
		}
		if e = checkConfig(); e != nil {
			return e
		}
		if u.Status != "active" {
			return domain.ErrForbidden
		}
		f.UserID = u.ID
		f.AuthEpoch = u.Epoch
		f.AuthTime = s.deps.Now().Unix()
		f.AMR = []string{"federated"}
		f.PrimaryMethod = "federated"
		f.Step = domain.StepConsent
		client, e := t.Client(f.ClientID)
		if e != nil {
			return e
		}
		if a.RequireMFA || u.TOTPSecret != "" || client.System {
			f.Step = domain.StepMFA
		}
		f.CSRF = secure.Random(32)
		if e = t.PutFlow(f); e != nil {
			return e
		}
		subject, clientID = u.ID, f.ClientID
		return t.Audit(audit(s.deps, scope.ID(), u.ID, "user.federation", c.ID))
	})
	return
}

type externalLinkTx interface {
	Session(string, bool) (domain.Session, error)
	User(string, bool) (domain.User, error)
	ExternalUser(string, string) (string, error)
	BindExternal(string, string, string) error
	PutFlow(domain.Flow) error
	Audit(domain.Audit) error
}

func (s AuthenticationService) linkExternal(t externalLinkTx, scope domain.Scope, f domain.Flow, c domain.Connection, identity federation.Identity, checkConfig func() error) error {
	session, e := t.Session(f.SessionID, false)
	if e != nil {
		return e
	}
	u, e := t.User(f.UserID, true)
	if e != nil {
		return e
	}
	now := s.deps.Now()
	recent := now.Add(-10 * time.Minute).Unix()
	if !session.ActiveFor(u, now) || session.ExpiresAt.Unix() <= now.Unix() || f.AuthEpoch != u.Epoch || session.AuthTime < recent || f.AuthTime < recent {
		return domain.ErrUnauthenticated
	}
	if e = checkConfig(); e != nil {
		return e
	}
	digest := s.deps.Digest(scope.ID(), "external:"+c.ID, c.Issuer+"\x00"+identity.Subject)
	existing, err := t.ExternalUser(c.ID, digest)
	if err == nil && existing != u.ID {
		return domain.ErrConflict
	}
	if errors.Is(err, domain.ErrNotFound) {
		if e = t.BindExternal(c.ID, digest, u.ID); e != nil {
			return e
		}
	} else if err != nil {
		return err
	}
	f.Completed = true
	f.Step = domain.StepAccountComplete
	if e = t.PutFlow(f); e != nil {
		return e
	}
	return t.Audit(audit(s.deps, scope.ID(), u.ID, "user.external_link", c.ID))
}
