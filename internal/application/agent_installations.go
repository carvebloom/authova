package application

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func (s AgentsService) CreateAgentInstallation(ctx context.Context, token string, scope domain.Scope, in AgentInstallationCreate, key string) (out domain.AgentInstallation, err error) {
	if !ValidAgentOperationKey(key) || !ValidReason(in.Reason) || !validAgentModes(in.Modes) || !validAgentScopes(in.Scopes) || !validAgentIdentifier(in.TenantID) || strings.TrimSpace(in.ResponsibleParty) == "" || len(in.ResponsibleParty) > 200 || in.Expires < s.deps.Now().Add(5*time.Minute).Unix() || in.Expires > s.deps.Now().Add(365*24*time.Hour).Unix() {
		return out, domain.ErrInvalid
	}
	// No self-reported membership: the trusted provisioner pins a user for each
	// tenant-scoped delegated installation. App-wide consent may omit a user.
	if in.TenantID != "" && slices.Contains(in.Modes, domain.AgentDelegated) && in.UserID == "" {
		return out, domain.ErrInvalid
	}
	fp := s.deps.Digest(scope.ID(), "idem-agent-installation", mustJSON(in))
	err = s.deps.AppManage(ctx, token, scope, ManagementAccess{Write: true, Private: true}, func(t ports.AppTx, o domain.Operator) error {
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
		// Match delegated issuance's User -> Agent lock order. The installation's
		// composite User FK also takes a row lock; taking Agent first can deadlock.
		if in.UserID != "" {
			u, e := t.User(in.UserID, true)
			if e != nil {
				return e
			}
			if u.Status != "active" {
				return domain.ErrForbidden
			}
		}
		a, e := t.SharedAgent(in.AgentID)
		if e != nil {
			return e
		}
		if a.Status != "active" || !subset(in.Modes, a.Modes) || !subset(in.Scopes, a.Scopes) || !slices.Contains(a.Resources, in.Resource) {
			return domain.ErrForbidden
		}
		if in.UserID != "" {
			u, e := t.User(in.UserID, false)
			if e != nil {
				return e
			}
			if u.Status != "active" {
				return domain.ErrForbidden
			}
		}
		out = domain.AgentInstallation{ID: ID(), AppID: scope.ID(), AgentID: a.ID, TenantID: in.TenantID, UserID: in.UserID, ResponsibleParty: in.ResponsibleParty, Resource: in.Resource, Scopes: in.Scopes, Modes: in.Modes, Status: "active", Version: 1, CreatedAt: s.deps.Now().UTC(), Expires: in.Expires}
		if slices.Contains(in.Modes, domain.AgentAutonomous) {
			out.AutonomousGrantID = ID()
		}
		if e = t.PutAgentInstallation(out); e != nil {
			return e
		}
		if out.AutonomousGrantID != "" {
			g := s.newAgentGrant(a, out, domain.AgentAutonomous, "", "", out.AutonomousGrantID)
			if e = t.PutAgentGrant(g); e != nil {
				return e
			}
			if e = t.Audit(agentGrantAudit(s.deps, g, o.ID, "agent.grant.create", in.Reason)); e != nil {
				return e
			}
		}
		if e = t.Audit(audit(s.deps, scope.ID(), o.ID, "agent.installation.create", out.ID, in.Reason)); e != nil {
			return e
		}
		raw, e = json.Marshal(out)
		if e != nil {
			return e
		}
		return t.PutIdempotency(idem, fp, raw, s.deps.Now().Add(10*time.Minute).Unix())
	})
	return
}
func (s AgentsService) newAgentGrant(a domain.Agent, i domain.AgentInstallation, mode, user, session, id string) domain.AgentGrant {
	return domain.AgentGrant{ID: id, AppID: i.AppID, AgentID: a.ID, InstallationID: i.ID, ClientID: a.ClientID, UserID: user, TenantID: i.TenantID, Mode: mode, Resource: i.Resource, Scopes: append([]string{}, i.Scopes...), Status: "active", Version: 1, CreatedAt: s.deps.Now().UTC(), Expires: min(i.Expires, s.deps.Now().Unix()+a.GrantTTL), SessionID: session}
}
func agentGrantAudit(source clock, g domain.AgentGrant, actor, action, reason string) domain.Audit {
	// These are identifiers and consent metadata, never tokens or proof material.
	return audit(source, g.AppID, actor, action, g.ID, mustJSON(struct {
		AgentID        string `json:"agent_id"`
		InstallationID string `json:"installation_id"`
		UserID         string `json:"user_id"`
		TenantID       string `json:"tenant_id"`
		Mode           string `json:"mode"`
		Reason         string `json:"reason"`
	}{g.AgentID, g.InstallationID, g.UserID, g.TenantID, g.Mode, reason}))
}
func (s AgentsService) UpdateAgentInstallation(t installationTx, o domain.Operator, id string, in AgentInstallationPatch) (domain.AgentInstallation, error) {
	if e := agentOwner(o); e != nil {
		return domain.AgentInstallation{}, e
	}
	if !ValidReason(in.Reason) || (in.Status != "active" && in.Status != "disabled") {
		return domain.AgentInstallation{}, domain.ErrInvalid
	}
	current, e := t.AgentInstallation(id, false)
	if e != nil {
		return current, e
	}
	if _, e = t.SharedAgent(current.AgentID); e != nil {
		return current, e
	}
	current, e = t.AgentInstallation(id, true)
	if e != nil {
		return current, e
	}
	if current.Version != in.Version {
		return current, domain.ErrConflict
	}
	current.Status = in.Status
	current.Version++
	if e = t.PutAgentInstallation(current); e != nil {
		return current, e
	}
	return current, t.Audit(audit(s.deps, current.AppID, o.ID, "agent.installation.update", id, in.Reason))
}
func (s AgentsService) RenewAutonomousAgent(t agentRenewTx, o domain.Operator, id string, in AgentVersionedReason) (domain.AgentInstallation, error) {
	if e := agentOwner(o); e != nil {
		return domain.AgentInstallation{}, e
	}
	if !ValidReason(in.Reason) {
		return domain.AgentInstallation{}, domain.ErrInvalid
	}
	i, e := t.AgentInstallation(id, false)
	if e != nil {
		return i, e
	}
	a, e := t.SharedAgent(i.AgentID)
	if e != nil {
		return i, e
	}
	i, e = t.AgentInstallation(id, true)
	if e != nil {
		return i, e
	}
	if i.Version != in.Version {
		return i, domain.ErrConflict
	}
	if a.Status != "active" || i.Status != "active" || i.Expires <= s.deps.Now().Unix() || !slices.Contains(i.Modes, domain.AgentAutonomous) {
		return i, domain.ErrForbidden
	}
	if i.AutonomousGrantID != "" {
		g, e := t.AgentGrant(i.AutonomousGrantID, true)
		if e != nil {
			return i, e
		}
		if g.Status == "active" {
			g.Status = "revoked"
			g.RevokedAt = s.deps.Now().Unix()
			g.Version++
			if e = t.PutAgentGrant(g); e != nil {
				return i, e
			}
			if e = t.Audit(agentGrantAudit(s.deps, g, o.ID, "agent.grant.revoke", in.Reason)); e != nil {
				return i, e
			}
		}
	}
	i.AutonomousGrantID = ID()
	i.Version++
	if e = t.PutAgentInstallation(i); e != nil {
		return i, e
	}
	g := s.newAgentGrant(a, i, domain.AgentAutonomous, "", "", i.AutonomousGrantID)
	if e = t.PutAgentGrant(g); e != nil {
		return i, e
	}
	return i, t.Audit(agentGrantAudit(s.deps, g, o.ID, "agent.grant.create", in.Reason))
}
func (s AgentsService) RevokeAgentGrant(t grantRevokeTx, actor, id string, in AgentVersionedReason, user string) (domain.AgentGrant, error) {
	if !ValidReason(in.Reason) {
		return domain.AgentGrant{}, domain.ErrInvalid
	}
	g, e := t.AgentGrant(id, false)
	if e != nil {
		return g, e
	}
	if user != "" && g.UserID != user {
		return domain.AgentGrant{}, domain.ErrNotFound
	}
	if _, e = t.SharedAgent(g.AgentID); e != nil {
		return g, e
	}
	if _, e = t.SharedAgentInstallation(g.InstallationID); e != nil {
		return g, e
	}
	g, e = t.AgentGrant(id, true)
	if e != nil {
		return g, e
	}
	if g.Version != in.Version {
		return g, domain.ErrConflict
	}
	if g.Status != "active" {
		return g, domain.ErrConflict
	}
	g.Status = "revoked"
	g.Version++
	g.RevokedAt = s.deps.Now().Unix()
	if e = t.PutAgentGrant(g); e != nil {
		return g, e
	}
	return g, t.Audit(agentGrantAudit(s.deps, g, actor, "agent.grant.revoke", in.Reason))
}
