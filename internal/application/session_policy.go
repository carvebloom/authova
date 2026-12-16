package application

import (
	"context"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type SessionPolicyChange struct {
	Version  int64  `json:"version"`
	Limit    *int   `json:"limit"`
	Hours    int    `json:"hours"`
	Overflow string `json:"overflow"`
	Reason   string `json:"reason"`
}
type SessionSettings struct {
	Version int64                `json:"version"`
	Policy  domain.SessionPolicy `json:"policy"`
}
type settingsTx interface {
	App() (domain.App, error)
	UpdateAppConfig(domain.App) error
	Audit(domain.Audit) error
}

func CanChangeSessions(actor domain.Operator) bool {
	return actor.Role == "owner" || actor.AppID == "" && actor.Role == "admin"
}
func (s SessionsService) Settings(t settingsTx, actor domain.Operator, c *SessionPolicyChange) (SessionSettings, error) {
	a, err := t.App()
	if err != nil {
		return SessionSettings{}, err
	}
	if c != nil {
		if !CanChangeSessions(actor) {
			return SessionSettings{}, domain.ErrForbidden
		}
		if c.Limit == nil || !ValidReason(c.Reason) {
			return SessionSettings{}, domain.ErrInvalid
		}
		policy := domain.SessionPolicy{Limit: *c.Limit, Hours: c.Hours, Overflow: c.Overflow}
		if !policy.Valid() {
			return SessionSettings{}, domain.ErrInvalid
		}
		if c.Version != a.Version {
			return SessionSettings{}, domain.ErrConflict
		}
		a.SessionPolicy = policy
		a.Version++
		if err = t.UpdateAppConfig(a); err != nil {
			return SessionSettings{}, err
		}
		if err = t.Audit(audit(a.ID, actor.ID, "app.session_policy_update", a.ID, c.Reason)); err != nil {
			return SessionSettings{}, err
		}
	}
	return SessionSettings{Version: a.Version, Policy: a.EffectiveSessions()}, nil
}

func (s SessionsService) Logout(ctx context.Context, scope domain.Scope, handle, mode string) error {
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		session, u, e := s.LockedSession(t, scope, handle, false)
		if e != nil {
			return e
		}
		switch mode {
		case "all":
			u.Epoch++
			if e = t.PutUser(u); e != nil {
				return e
			}
			if e = t.RevokeSessions(u.ID); e != nil {
				return e
			}
			return t.Audit(audit(scope.ID(), u.ID, "session.logout_all", u.ID))
		case "", "current":
			session.Ended = s.deps.Now().UTC()
			session.Status = "revoked"
			if e = t.PutSession(session); e != nil {
				return e
			}
			return t.Audit(audit(scope.ID(), u.ID, "session.logout", session.ID))
		default:
			return domain.ErrInvalid
		}
	})
}
