package application

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

// LoginState is private to the adapter. Project the page fields explicitly.
type LoginState struct {
	App                         domain.App
	Flow                        domain.Flow
	Connections                 []domain.Connection
	SystemClient, NeedsMFASetup bool
	ClientName, NewCookie       string
	Agent                       domain.Agent
	Installation                domain.AgentInstallation
	Offer                       OrganizationLogin
	Team                        bool
}

func (s AuthenticationService) LoadLogin(ctx context.Context, scope domain.Scope, id, cookieValue, browserHandle string, initial bool) (LoginState, error) {
	var result LoginState
	e := s.store.App(ctx, scope, initial, func(t ports.AppTx) error {
		var e error
		result.App, e = t.App()
		if e != nil {
			return e
		}
		result.Flow, e = t.Flow(id, initial)
		if e != nil {
			return e
		}
		if result.Flow.Expires <= s.deps.Now().Unix() {
			return domain.ErrExpired
		}
		if result.App.Status != "active" {
			return domain.ErrForbidden
		}
		if result.Flow.CookieDigest == "" && initial {
			result.NewCookie = secure.Random(32)
			result.Flow.CookieDigest = s.deps.Digest(result.App.ID, "flow-cookie", result.NewCookie)
			result.Flow.CSRF = secure.Random(32)
			if e = t.PutFlow(result.Flow); e != nil {
				return e
			}
			cookieValue = result.NewCookie
		}
		if cookieValue == "" || !secure.Equal(result.Flow.CookieDigest, s.deps.Digest(result.App.ID, "flow-cookie", cookieValue)) {
			return domain.ErrForbidden
		}
		client, clientErr := t.Client(result.Flow.ClientID)
		if clientErr != nil {
			return clientErr
		}
		if browserHandle != "" {
			if initial && result.Flow.Step == domain.StepChoose {
				result.Offer, e = s.deps.OrganizationLogin(t, scope, result.Flow, browserHandle)
				if e != nil && !errors.Is(e, domain.ErrNotFound) && !errors.Is(e, domain.ErrForbidden) && !errors.Is(e, domain.ErrUnauthenticated) {
					return e
				}
			}
		}
		if !client.System {
			org := client.OrganizationID
			if org != "" {
				o, err := t.ViewOrganization(org).Organization()
				if err != nil {
					return err
				}
				result.Team = o.Status == "active"
			}
		}
		result.SystemClient = client.System
		result.ClientName = client.Name
		var ar struct {
			AgentInstallationID string
			Scopes              []string
		}
		if len(result.Flow.Data) > 0 && json.Unmarshal(result.Flow.Data, &ar) != nil {
			return domain.ErrUnavailable
		}
		var isAgent bool
		if result.Flow.Purpose == "authorize" || ar.AgentInstallationID != "" {
			result.Agent, result.Installation, isAgent, e = s.agents.AgentContext(t, result.Flow.ClientID, ar.AgentInstallationID, domain.AgentDelegated, result.Flow.UserID, ar.Scopes, false)
		}
		if e != nil {
			return e
		}
		if !isAgent {
			result.Agent = domain.Agent{}
		}

		if result.Flow.Step == "mfa" && result.Flow.UserID != "" {
			u, err := t.User(result.Flow.UserID, false)
			if err != nil {
				return err
			}
			result.NeedsMFASetup = u.TOTPSecret == ""
		}
		if !result.App.AuthenticationPolicy().FederationEnabled {
			return nil
		}
		result.Connections, e = t.Connections()
		active := result.Connections[:0]
		for _, c := range result.Connections {
			if c.Status == "active" {
				active = append(active, c)
			}
		}
		result.Connections = active
		return e
	})
	if e != nil {
		return LoginState{}, e
	}
	return result, nil
}

func (s AuthenticationService) CancelLogin(ctx context.Context, scope domain.Scope, id string) error {
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		f, err := t.Flow(id, true)
		if err != nil {
			return err
		}
		if err = s.deps.LiveFlow(f); err != nil {
			return err
		}
		f.Completed = true
		f.Step = domain.StepCancelled
		return t.PutFlow(f)
	})
}

// Reload only persisted state after a form action. Never repeat the action.
func (s AuthenticationService) ReloadLogin(ctx context.Context, scope domain.Scope, id string) (LoginState, error) {
	var state LoginState
	err := s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		var err error
		state.Flow, err = t.Flow(id, false)
		if err != nil {
			return err
		}
		state.App, err = t.App()
		if err != nil {
			return err
		}
		if state.Flow.Step == "mfa" && state.Flow.UserID != "" {
			u, err := t.User(state.Flow.UserID, false)
			if err != nil {
				return err
			}
			state.NeedsMFASetup = u.TOTPSecret == ""
		}
		return nil
	})
	return state, err
}
