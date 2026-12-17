package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

type AgentCreate struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Kind         string   `json:"kind"`
	Modes        []string `json:"allowed_modes"`
	Scopes       []string `json:"allowed_scopes"`
	Resources    []string `json:"allowed_resources"`
	RedirectURIs []string `json:"redirect_uris"`
	TokenTTL     int64    `json:"token_ttl_seconds"`
	GrantTTL     int64    `json:"grant_ttl_seconds"`
}
type CreatedAgent struct {
	Agent  domain.Agent `json:"agent"`
	Secret string       `json:"client_secret,omitempty"`
}
type AgentPatch struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Status      *string `json:"status"`
	Version     int64   `json:"config_version"`
	Reason      string  `json:"reason"`
}
type AgentInstallationCreate struct {
	AgentID          string   `json:"agent_id"`
	TenantID         string   `json:"tenant_id"`
	UserID           string   `json:"user_id"`
	ResponsibleParty string   `json:"responsible_party"`
	Resource         string   `json:"resource"`
	Scopes           []string `json:"allowed_scopes"`
	Modes            []string `json:"allowed_modes"`
	Expires          int64    `json:"expires_at"`
	Reason           string   `json:"reason"`
}
type AgentVersionedReason struct {
	Version int64  `json:"config_version"`
	Reason  string `json:"reason"`
}
type AgentInstallationPatch struct {
	Status  string `json:"status"`
	Version int64  `json:"config_version"`
	Reason  string `json:"reason"`
}

func validAgentReason(reason string) bool {
	return strings.TrimSpace(reason) != "" && len(reason) <= 500
}
func agentOwner(o domain.Operator) error {
	if o.Role != "owner" {
		return domain.ErrForbidden
	}
	return nil
}
func validAgentModes(modes []string) bool {
	if len(modes) < 1 || len(modes) > 2 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range modes {
		if (m != domain.AgentDelegated && m != domain.AgentAutonomous) || seen[m] {
			return false
		}
		seen[m] = true
	}
	return true
}
func validAgentScopes(scopes []string) bool {
	if len(scopes) < 1 || len(scopes) > 27 {
		return false
	}
	seen := map[string]bool{}
	for _, s := range scopes {
		if len(s) < 1 || len(s) > 128 || seen[s] || slices.Contains([]string{"openid", "profile", "email", "phone", "offline_access"}, s) {
			return false
		}
		for _, c := range s {
			if c < 0x21 || c > 0x7e || c == '"' || c == '\\' {
				return false
			}
		}
		seen[s] = true
	}
	return true
}
func subset(values, ceiling []string) bool {
	for _, v := range values {
		if !slices.Contains(ceiling, v) {
			return false
		}
	}
	return true
}
func validAgentIdentifier(id string) bool {
	if len(id) > 128 || strings.TrimSpace(id) != id {
		return false
	}
	for _, c := range id {
		if c < 0x21 || c > 0x7e {
			return false
		}
	}
	return true
}
func (s AgentsService) validAgentResource(raw string) bool {
	if len(raw) > 2048 {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return false
	}
	return (u.Scheme == "urn" && u.Opaque != "") || (u.Host != "" && (u.Scheme == "https" || (s.insecure && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))))
}
func (s AgentsService) CreateAgent(ctx context.Context, token string, scope domain.Scope, in AgentCreate, key string) (out CreatedAgent, err error) {
	if !ValidAgentOperationKey(key) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 200 || len(in.Description) > 2000 || !validAgentModes(in.Modes) || !validAgentScopes(in.Scopes) || len(in.Resources) < 1 || len(in.Resources) > 16 || in.TokenTTL < 30 || in.TokenTTL > 300 || in.GrantTTL < 300 || in.GrantTTL > 2592000 {
		return out, domain.ErrInvalid
	}
	for i, r := range in.Resources {
		if !s.validAgentResource(r) || slices.Contains(in.Resources[:i], r) {
			return out, domain.ErrInvalid
		}
	}
	grants := []string{}
	scopes := append([]string{}, in.Scopes...)
	if slices.Contains(in.Modes, domain.AgentDelegated) {
		if len(in.RedirectURIs) == 0 {
			return out, domain.ErrInvalid
		}
		grants = append(grants, "authorization_code", "refresh_token")
		scopes = append(scopes, "openid", "offline_access")
	}
	if slices.Contains(in.Modes, domain.AgentAutonomous) {
		if in.Kind != "confidential" {
			return out, domain.ErrInvalid
		}
		grants = append(grants, "client_credentials")
	}
	c := domain.Client{ID: ID(), AppID: scope.ID(), ClientID: "ava_" + strings.ReplaceAll(ID(), "-", ""), Name: in.Name, Kind: in.Kind, Status: "active", RedirectURIs: in.RedirectURIs, Scopes: scopes, Audiences: in.Resources, IntrospectionAudiences: []string{}, Grants: grants, Version: 1, CreatedAt: s.deps.Now().UTC()}
	if c.RedirectURIs == nil {
		c.RedirectURIs = []string{}
	}
	if !validClient(c, s.insecure) {
		return out, domain.ErrInvalid
	}
	if c.Kind == "confidential" {
		out.Secret = secure.Random(32)
		c.SecretDigest = s.deps.Digest(scope.ID(), "client-secret", out.Secret)
	}
	out.Agent = domain.Agent{ID: ID(), AppID: scope.ID(), ClientID: c.ClientID, Name: in.Name, Description: in.Description, Kind: in.Kind, Status: "active", Modes: in.Modes, Scopes: in.Scopes, Resources: in.Resources, TokenTTL: in.TokenTTL, GrantTTL: in.GrantTTL, Version: 1, CreatedAt: s.deps.Now().UTC()}
	fp := s.deps.Digest(scope.ID(), "idem-agent", mustJSON(in))
	err = s.deps.AppManage(ctx, token, scope, ManagementAccess{Write: true, Private: false}, func(t ports.AppTx, o domain.Operator) error {
		if e := agentOwner(o); e != nil {
			return e
		}
		idem := s.deps.Digest(scope.ID(), "idempotency-actor", o.ID+":"+key)
		raw, e := t.Idempotency(idem, fp)
		if e == nil {
			return json.Unmarshal(raw, &out)
		}
		if !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		if e = t.PutClient(c); e != nil {
			return e
		}
		if e = t.PutAgent(out.Agent); e != nil {
			return e
		}
		if e = t.Audit(audit(scope.ID(), o.ID, "agent.create", out.Agent.ID)); e != nil {
			return e
		}
		raw, e = json.Marshal(out)
		if e != nil {
			return e
		}
		return t.PutIdempotency(idem, fp, raw, s.deps.Now().Add(10*time.Minute).Unix())
	})
	if err != nil {
		out.Secret = ""
	}
	return
}
func (s AgentsService) UpdateAgent(t agentUpdateTx, o domain.Operator, id string, in AgentPatch) (domain.Agent, error) {
	if e := agentOwner(o); e != nil {
		return domain.Agent{}, e
	}
	if !validAgentReason(in.Reason) {
		return domain.Agent{}, domain.ErrInvalid
	}
	a, e := t.Agent(id, true)
	if e != nil {
		return a, e
	}
	if in.Version != a.Version {
		return a, domain.ErrConflict
	}
	if in.Name != nil {
		if strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 200 {
			return a, domain.ErrInvalid
		}
		a.Name = *in.Name
	}
	if in.Description != nil {
		if len(*in.Description) > 2000 {
			return a, domain.ErrInvalid
		}
		a.Description = *in.Description
	}
	if in.Status != nil {
		if *in.Status != "active" && *in.Status != "disabled" {
			return a, domain.ErrInvalid
		}
		a.Status = *in.Status
	}
	a.Version++
	if e = t.PutAgent(a); e != nil {
		return a, e
	}
	return a, t.Audit(audit(a.AppID, o.ID, "agent.update", a.ID, in.Reason))
}
