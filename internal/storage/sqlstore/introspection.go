package sqlstore

import (
	"database/sql"

	"github.com/carvebloom/authova/internal/domain"
)

// IntrospectionState reads the authenticated resource configuration and all token
// liveness facts in one primary statement, never a cached positive decision.
func (t *tx) IntrospectionState(client, id string) (domain.Client, domain.TokenState, bool, error) {
	now := t.store.now().Unix()
	return t.scanIntrospection(client, t.one(introspectionQuery, now, now, now, id, t.app, client))
}

type introspectionRow interface{ Scan(...any) error }

func (t *tx) scanIntrospection(client string, row introspectionRow) (domain.Client, domain.TokenState, bool, error) {
	var requester domain.Client
	var token domain.TokenState
	var clientData, sessionData []byte
	var idValue, issuedClient, userID, sessionID sql.NullString
	var agentID, installationID, grantID, tenantID, mode, agentUser sql.NullString
	var agentVersion, installationVersion, grantVersion sql.NullInt64
	var expiry sql.NullInt64
	var clientStatus string
	var active, mfa int
	e := row.Scan(&clientData, &clientStatus, &idValue, &issuedClient, &userID, &sessionID, &expiry, &mfa, &token.KeyEpoch, &agentID, &installationID, &grantID, &tenantID, &mode, &agentUser, &agentVersion, &installationVersion, &grantVersion, &active, &sessionData)
	if e != nil {
		return requester, token, false, classify(e)
	}
	if requester, e = t.introspectionClient(clientData); e != nil {
		return requester, token, false, e
	}
	if requester.AppID != t.app || requester.ClientID != client || client == "" {
		return domain.Client{}, domain.TokenState{}, false, domain.ErrUnavailable
	}
	requester.Status = clientStatus
	token.ID, token.ClientID, token.UserID, token.SessionID, token.Expires = idValue.String, issuedClient.String, userID.String, sessionID.String, expiry.Int64
	token.Subject = token.UserID
	if token.Subject == "" {
		token.Subject = token.ClientID
	}
	if agentID.Valid {
		token.Agent = &domain.AgentTokenBinding{TokenID: token.ID, AgentID: agentID.String, InstallationID: installationID.String, GrantID: grantID.String, TenantID: tenantID.String, Mode: mode.String, UserID: agentUser.String, AgentVersion: agentVersion.Int64, InstallationVersion: installationVersion.Int64, GrantVersion: grantVersion.Int64}
	}
	token.RequiresMFA = mfa == 1
	if active == 1 {
		ok, err := t.tokenMFA(token.RequiresMFA, token.UserID, token.SessionID, sessionData)
		if err != nil {
			return requester, token, false, err
		}
		if !ok {
			active = 0
		}
	}
	return requester, token, active == 1, nil
}

const introspectionQuery = `SELECT c.payload,c.status,x.id,x.client_id,x.user_id,x.session_id,x.expires_at,a.require_mfa,a.key_epoch,ab.agent_id,ab.installation_id,ab.grant_id,ab.tenant_id,ab.mode,ab.user_id,ab.agent_version,ab.installation_version,ab.grant_version,
 CASE WHEN x.id IS NOT NULL AND ` + tokenLiveness + ` THEN 1 ELSE 0 END,
 ` + sessionProof + `
 FROM clients c JOIN apps a ON a.id=c.app_id
 LEFT JOIN access_tokens x ON x.app_id=c.app_id AND x.id=?
` + authorityJoins + ` WHERE c.app_id=? AND c.client_id=?`

const activeTokenQuery = `SELECT x.payload,a.require_mfa,` + sessionProof + activeTokenFrom

const activeTokenFrom = `
 FROM access_tokens x JOIN apps a ON a.id=x.app_id
` + authorityJoins + ` WHERE x.app_id=? AND x.id=? AND ` + tokenLiveness

const sessionProof = `CASE WHEN a.require_mfa=1 AND x.user_id IS NOT NULL THEN s.payload ELSE NULL END`

// Both readers use one primary statement. Only persisted agent and organization
// membership facts can select the optional branches, never unverified claims.
const authorityJoins = ` LEFT JOIN clients issued ON issued.app_id=x.app_id AND issued.client_id=x.client_id
 LEFT JOIN users u ON u.app_id=x.app_id AND u.id=x.user_id
 LEFT JOIN sessions s ON s.app_id=x.app_id AND s.id=x.session_id
 LEFT JOIN refresh_families f ON f.app_id=x.app_id AND f.id=x.family_id
 LEFT JOIN agents ag ON ag.app_id=x.app_id AND ag.client_id=x.client_id
 LEFT JOIN agent_tokens ab ON ab.app_id=x.app_id AND ab.token_id=x.id
`

const tokenLiveness = `x.revoked=0 AND x.expires_at>? AND a.status='active' AND issued.status='active'
 AND (x.user_id IS NULL OR (u.status='active' AND s.status='active' AND s.expires_at>? AND s.session_epoch=u.session_epoch AND s.user_id=u.id))
 AND (x.family_id IS NULL OR (f.revoked=0 AND f.expires_at>? AND f.client_id=x.client_id AND f.session_id=x.session_id))
 AND ` + agentLiveness + ` AND ` + organizationLiveness

const agentLiveness = `(ag.id IS NULL OR (ag.status='active' AND ab.agent_id=ag.id AND EXISTS (
 SELECT 1 FROM agent_installations ai
 JOIN agent_grants gg ON gg.app_id=ai.app_id AND gg.installation_id=ai.id
 WHERE ai.app_id=ab.app_id AND ai.id=ab.installation_id AND gg.id=ab.grant_id
 AND ai.status='active' AND gg.status='active'
 AND ai.expires_at>=x.expires_at AND gg.expires_at>=x.expires_at
 AND ab.tenant_id=ai.tenant_id AND ai.agent_id=ag.id AND gg.agent_id=ag.id
 AND ab.agent_version=ag.config_version AND ab.installation_version=ai.config_version AND ab.grant_version=gg.config_version
 AND ((x.user_id IS NOT NULL AND gg.user_id=x.user_id AND ab.user_id=x.user_id AND ab.mode='delegated')
 OR (x.user_id IS NULL AND gg.user_id IS NULL AND ab.user_id='' AND ab.mode='autonomous')))))`

const organizationLiveness = `(NOT EXISTS (SELECT 1 FROM organizations realm WHERE realm.app_id=x.app_id) OR issued.client_id=CONCAT('avm_',a.app_key) OR
 EXISTS (
 SELECT 1 FROM organization_tokens ot
 JOIN organizations og ON og.app_id=ot.app_id AND og.id=ot.organization_id
 JOIN organization_members om ON om.app_id=ot.app_id AND om.organization_id=ot.organization_id AND om.id=ot.member_id
 JOIN organization_client_admissions oa ON oa.app_id=ot.app_id AND oa.id=ot.admission_id
 WHERE ot.app_id=x.app_id AND ot.token_id=x.id AND issued.organization_id=og.id AND og.status='active'
 AND om.status='active' AND oa.status='active'
 AND om.user_id=x.user_id AND oa.member_id=om.id AND oa.organization_id=og.id AND oa.client_id=x.client_id
 AND ot.organization_version=og.config_version AND ot.member_version=om.config_version AND ot.admission_version=oa.config_version))`

// tokenMFA is shared by full-token and projection readers. Proof bytes must come
// from the same primary statement as liveness; do not add a second snapshot read.
func (t *tx) tokenMFA(required bool, userID, sessionID string, data []byte) (bool, error) {
	if !required || userID == "" {
		return true, nil
	}
	var session domain.Session
	if err := t.open("session", data, &session); err != nil {
		return false, err
	}
	return session.ID == sessionID && session.UserID == userID && session.MFATime > 0, nil
}
