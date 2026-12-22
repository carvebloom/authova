package application

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/carvebloom/authova/internal/domain"
)

// AgentContext validates the preregistered installation at every boundary.
// The bool distinguishes ordinary OAuth clients from Agent clients; failures
// must never fall back to issuing an ordinary unrestricted token.
func (s AgentsService) AgentContext(t agentContextReader, client, installation, mode, user string, scopes []string, lock bool) (a domain.Agent, i domain.AgentInstallation, isAgent bool, err error) {
	a, err = t.AgentByClient(client)
	if errors.Is(err, domain.ErrNotFound) {
		if installation != "" {
			err = domain.ErrForbidden
		} else {
			err = nil
		}
		return
	}
	if err != nil {
		return a, i, true, err
	}
	isAgent = true
	if lock {
		a, err = t.SharedAgent(a.ID)
		if err != nil {
			return
		}
	}
	if a.Status != "active" || !slices.Contains(a.Modes, mode) || installation == "" {
		err = domain.ErrForbidden
		return
	}
	if lock {
		i, err = t.SharedAgentInstallation(installation)
	} else {
		i, err = t.AgentInstallation(installation, false)
	}
	if err != nil {
		return
	}
	if i.AgentID != a.ID || i.Status != "active" || i.Expires <= s.deps.Now().Unix() || !slices.Contains(i.Modes, mode) {
		err = domain.ErrForbidden
		return
	}
	if user != "" && i.UserID != "" && i.UserID != user {
		err = domain.ErrForbidden
		return
	}
	business := AgentBusinessScopes(scopes)
	if !validAgentScopes(business) || !subset(business, a.Scopes) || !subset(business, i.Scopes) {
		err = domain.ErrForbidden
		return
	}
	return
}
func AgentBusinessScopes(scopes []string) []string {
	out := []string{}
	for _, v := range scopes {
		if !slices.Contains([]string{"openid", "profile", "email", "phone", "offline_access"}, v) {
			out = append(out, v)
		}
	}
	return out
}

// CompleteAgentConsent runs inside the locked login transaction after MFA and
// current authentication policy checks. A delegated grant cannot be created by
// a management API or by the Agent itself.
func (s AgentsService) CompleteAgentConsent(t agentConsentTx, scope domain.Scope, f *domain.Flow, session domain.Session) error {
	var request struct {
		AgentInstallationID string
		AgentGrantID        string
		AgentGrantExpires   int64
		Scopes              []string
	}
	if json.Unmarshal(f.Data, &request) != nil {
		return domain.ErrUnavailable
	}
	a, i, agent, e := s.AgentContext(t, f.ClientID, request.AgentInstallationID, domain.AgentDelegated, f.UserID, request.Scopes, true)
	if e != nil {
		return e
	}
	if !agent {
		return nil
	}
	g := s.newAgentGrant(a, i, domain.AgentDelegated, f.UserID, session.ID, ID())
	g.Scopes = AgentBusinessScopes(request.Scopes)
	if request.AgentGrantExpires <= s.deps.Now().Unix() {
		return domain.ErrExpired
	}
	g.Expires = min(g.Expires, request.AgentGrantExpires)
	if e = t.PutAgentGrant(g); e != nil {
		return e
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(f.Data, &data) != nil {
		return domain.ErrUnavailable
	}
	data["AgentGrantID"], _ = json.Marshal(g.ID)
	f.Data, e = json.Marshal(data)
	if e != nil {
		return e
	}
	return t.Audit(agentGrantAudit(s.deps, g, f.UserID, "agent.grant.consent", "explicit_browser_consent"))
}

// AgentIssuance bounds every new access/refresh issuance by a current grant.
func (s AgentsService) AgentIssuance(t agentIssuanceTx, tok *domain.Token, installation, grantID, mode string) (*domain.AgentTokenBinding, error) {
	a, i, agent, e := s.AgentContext(t, tok.ClientID, installation, mode, tok.UserID, tok.Scopes, true)
	if e != nil {
		return nil, e
	}
	if !agent {
		return nil, nil
	}
	if mode == domain.AgentAutonomous {
		grantID = i.AutonomousGrantID
	}
	if grantID == "" {
		return nil, domain.ErrForbidden
	}
	g, e := t.SharedAgentGrant(grantID)
	if e != nil {
		return nil, e
	}
	if g.Status != "active" || g.Expires <= s.deps.Now().Unix() || g.AgentID != a.ID || g.InstallationID != i.ID || g.ClientID != tok.ClientID || g.UserID != tok.UserID || g.Mode != mode || g.TenantID != i.TenantID || g.Resource != i.Resource || (mode == domain.AgentDelegated && (g.SessionID != tok.SessionID || g.UserID == "")) || !subset(AgentBusinessScopes(tok.Scopes), g.Scopes) {
		return nil, domain.ErrForbidden
	}
	tok.Expires = min(tok.Expires, s.deps.Now().Unix()+a.TokenTTL, g.Expires, i.Expires)
	tok.Audiences = []string{i.Resource}
	return &domain.AgentTokenBinding{TokenID: tok.ID, AgentID: a.ID, InstallationID: i.ID, GrantID: g.ID, TenantID: i.TenantID, Mode: mode, UserID: g.UserID, AgentVersion: a.Version, InstallationVersion: i.Version, GrantVersion: g.Version}, nil
}

// agentClientManagement closes the legacy Client API route around Agent owner
// controls. The caller is the current operator verified by AppManage.
func agentClientManagement(t interface {
	AgentByClient(string) (domain.Agent, error)
}, actor domain.Operator, clientID string) (*domain.Agent, error) {
	a, e := t.AgentByClient(clientID)
	if errors.Is(e, domain.ErrNotFound) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if actor.Role != "owner" {
		return nil, domain.ErrForbidden
	}
	return &a, nil
}
func agentClientWithinCeiling(a domain.Agent, c domain.Client) bool {
	allowedScopes := append(append([]string{}, a.Scopes...), "openid", "offline_access")
	allowedGrants := []string{}
	if slices.Contains(a.Modes, domain.AgentDelegated) {
		allowedGrants = append(allowedGrants, "authorization_code", "refresh_token")
	}
	if slices.Contains(a.Modes, domain.AgentAutonomous) {
		allowedGrants = append(allowedGrants, "client_credentials")
	}
	return len(c.IntrospectionAudiences) == 0 && subset(c.Scopes, allowedScopes) && subset(c.Audiences, a.Resources) && subset(c.Grants, allowedGrants)
}

// ValidAgentOperationKey keeps the create/readback identifier URI-safe.
func ValidAgentOperationKey(key string) bool {
	if len(key) < 8 || len(key) > 128 {
		return false
	}
	for _, c := range key {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~') {
			return false
		}
	}
	return true
}
