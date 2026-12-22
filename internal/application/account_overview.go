package application

import (
	"context"
	"errors"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

// AccountOverview is an internal read model. Only the adapter's public
// connection projection may be rendered in the account page.
type AccountOverview struct {
	Session     domain.Session
	User        domain.User
	Connections []domain.Connection
	Bindings    map[string]int
	Team        bool
}

func (s SessionsService) AccountOverview(ctx context.Context, scope domain.Scope, handle string, includeDetails bool) (AccountOverview, error) {
	var result AccountOverview
	err := s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		session, user, err := s.AuthenticatedSession(t, scope, handle, false)
		if err != nil {
			return err
		}
		result.Session, result.User = session, user
		if !includeDetails {
			return nil
		}
		if session.ClientID != "" {
			_, lookup := managerProof(t, user.ID, session.ClientID)
			if lookup != nil && !errors.Is(lookup, domain.ErrForbidden) && !errors.Is(lookup, domain.ErrNotFound) {
				return lookup
			}
			result.Team = lookup == nil
		}
		result.Connections, err = t.Connections()
		if err != nil {
			return err
		}
		bindings, err := t.ExternalBindings(user.ID)
		if err != nil {
			return err
		}
		result.Bindings = make(map[string]int, len(bindings))
		for _, b := range bindings {
			result.Bindings[b.ConnectionID] = b.Count
		}
		return nil
	})
	return result, err
}

func (s SessionsService) BeginAccountFlow(ctx context.Context, scope domain.Scope, session domain.Session, user domain.User, link bool) (domain.Flow, string, error) {
	now := s.deps.Now()
	if session.AuthTime < now.Add(-10*time.Minute).Unix() || session.ClientID == "" || !session.ActiveFor(user, now) {
		return domain.Flow{}, "", domain.ErrUnauthenticated
	}
	flow := domain.Flow{ID: secure.Random(32), ClientID: session.ClientID, SessionID: session.ID, UserID: user.ID, AuthTime: session.AuthTime, AuthEpoch: user.Epoch, MFATime: session.MFATime, AMR: session.AMR, Step: domain.StepChoose, Purpose: "change_identifier", Expires: now.Add(10 * time.Minute).Unix(), CSRF: secure.Random(32)}
	handle := secure.Random(32)
	flow.CookieDigest = s.deps.Digest(scope.ID(), "flow-cookie", handle)
	if link {
		flow.Purpose = "link"
	}
	err := s.store.App(ctx, scope, true, func(t ports.AppTx) error { return t.PutFlow(flow) })
	return flow, handle, err
}
