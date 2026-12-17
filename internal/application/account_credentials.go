package application

import (
	"context"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Only return account-visible metadata. Keep credential records inside the transaction.
type AccountPasskey struct {
	ID, Name   string
	Version    int64
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

type AccountPasskeys struct {
	Enabled, Available bool
	Items              []AccountPasskey
}

func (s PasskeysService) AccountKeys(ctx context.Context, scope domain.Scope, handle string) (AccountPasskeys, error) {
	var page AccountPasskeys
	err := s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		_, user, err := s.sessions.AuthenticatedSession(t, scope, handle, false)
		if err != nil {
			return err
		}
		app, err := t.App()
		if err != nil {
			return err
		}
		keys, err := t.Passkeys(user.ID)
		if err != nil {
			return err
		}
		page.Enabled = app.AuthenticationPolicy().PasskeyEnabled
		page.Available = s.PasskeyAvailable(app)
		page.Items = make([]AccountPasskey, 0, len(keys))
		for _, key := range keys {
			item := AccountPasskey{ID: key.ID, Name: key.Name, Version: key.Version, CreatedAt: key.CreatedAt}
			if key.Version > 1 {
				item.LastUsedAt = &key.UpdatedAt
			}
			page.Items = append(page.Items, item)
		}
		return nil
	})
	return page, err
}

type AccountGrant struct {
	Grant domain.AgentGrant
	Name  string
	Live  bool
}
type AccountGrants struct {
	Items []AccountGrant
	Next  string
}
type accountGrantReader interface {
	AgentGrants(domain.AgentFilter) ([]domain.AgentGrant, error)
	AgentNames([]string) (map[string]string, error)
}

func (s SessionsService) AccountAgentGrants(ctx context.Context, scope domain.Scope, handle, after string, limit int) (AccountGrants, error) {
	var page AccountGrants
	err := s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		_, user, err := s.AuthenticatedSession(t, scope, handle, false)
		if err != nil {
			return err
		}
		page, err = readAccountGrants(t, user.ID, after, limit, s.deps.Now())
		return err
	})
	return page, err
}

func readAccountGrants(t accountGrantReader, user, after string, limit int, now time.Time) (AccountGrants, error) {
	if user == "" || limit < 1 || limit > 100 {
		return AccountGrants{}, domain.ErrInvalid
	}
	grants, err := t.AgentGrants(domain.AgentFilter{After: after, Limit: limit + 1, UserID: user})
	if err != nil || len(grants) == 0 {
		return AccountGrants{}, err
	}
	var page AccountGrants
	if len(grants) > limit {
		page.Next = grants[limit-1].ID
		grants = grants[:limit]
	}
	ids := make([]string, 0, len(grants))
	seen := make(map[string]bool, len(grants))
	for _, g := range grants {
		if g.UserID != user || g.AgentID == "" {
			return AccountGrants{}, domain.ErrUnavailable
		}
		if !seen[g.AgentID] {
			ids = append(ids, g.AgentID)
			seen[g.AgentID] = true
		}
	}
	names, err := t.AgentNames(ids)
	if err != nil {
		return AccountGrants{}, err
	}
	page.Items = make([]AccountGrant, 0, len(grants))
	for _, g := range grants {
		name, ok := names[g.AgentID]
		if !ok {
			return AccountGrants{}, domain.ErrNotFound
		}
		page.Items = append(page.Items, AccountGrant{Grant: g, Name: name, Live: g.Status == "active" && g.Expires > now.Unix()})
	}
	return page, nil
}

func (s SessionsService) RevokeAccountGrant(ctx context.Context, scope domain.Scope, handle, id string, version int64) error {
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		_, user, err := s.AuthenticatedSession(t, scope, handle, false)
		if err != nil {
			return err
		}
		_, err = s.agents.RevokeAgentGrant(t, user.ID, id, AgentVersionedReason{Version: version, Reason: "user_revoked_from_account"}, user.ID)
		return err
	})
}
