package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

func (s *Storage) requestToken(ctx context.Context, r op.TokenRequest, family string) (domain.Token, error) {
	info := req(ctx)
	a, e := info.Tx.App()
	if e != nil {
		return domain.Token{}, e
	}
	if a.Status != "active" {
		return domain.Token{}, domain.ErrForbidden
	}
	now := s.Service.Now()
	tok := domain.Token{ID: application.ID(), Subject: r.GetSubject(), Scopes: r.GetScopes(), Audiences: r.GetAudience(), Created: now.Unix(), Expires: now.Add(5 * time.Minute).Unix(), FamilyID: family}
	switch v := r.(type) {
	case *Request:
		if v.UserID == "" || v.SessionID == "" {
			return tok, domain.ErrUnauthenticated
		}
		tok.ClientID = v.ClientID
		tok.UserID = v.UserID
		tok.SessionID = v.SessionID
		tok.AuthTime = v.AuthTime
		tok.AMR = v.AMR
	case *RefreshRequest:
		if v.Value.UserID == "" || v.Value.SessionID == "" {
			return tok, domain.ErrUnauthenticated
		}
		tok.ClientID = v.Value.ClientID
		tok.UserID = v.Value.UserID
		tok.SessionID = v.Value.SessionID
		tok.AuthTime = v.Value.AuthTime
		tok.AMR = v.Value.AMR
	case *machineRequest:
		tok.ClientID = v.client
	default:
		return tok, domain.ErrForbidden
	}
	authorization := s.Service.Authorization()
	c, e := authorization.GrantClient(info.Tx, tok)
	if e != nil {
		return tok, e
	}
	if c.System {
		role, e := info.Tx.AdminRole(tok.UserID)
		if e != nil {
			return tok, dependency(ctx, e)
		}
		if role == "" {
			return tok, domain.ErrForbidden
		}
		session, e := info.Tx.Session(tok.SessionID, false)
		if e != nil {
			return tok, e
		}
		if session.MFATime == 0 {
			return tok, domain.ErrForbidden
		}
	}

	if tok.UserID != "" {
		ok, err := authorization.RecordGrant(info.Tx, &tok, a.RequireMFA)
		if err != nil {
			return tok, err
		}
		if !ok {
			return tok, oidc.ErrInvalidGrant().WithDescription("session no longer valid")
		}
	}
	proof, e := application.OrganizationProof(info.Tx, tok.UserID, tok.ClientID)
	if e != nil {
		return tok, organizationProtocolError(ctx, e)
	}
	var issued *domain.OrganizationAdmission
	switch v := r.(type) {
	case *Request:
		issued = v.OrganizationAdmission
	case *RefreshRequest:
		issued = v.Value.OrganizationAdmission
	}
	if (proof == nil) != (issued == nil) || (proof != nil && *proof != *issued) {
		return tok, oidc.ErrInvalidGrant().WithDescription("organization admission changed")
	}
	info.OrganizationAdmission = proof
	installation, grantID, mode := "", "", domain.AgentAutonomous
	switch v := r.(type) {
	case *Request:
		installation, grantID, mode = v.AgentInstallationID, v.AgentGrantID, domain.AgentDelegated
	case *RefreshRequest:
		installation, grantID, mode = v.Value.AgentInstallationID, v.Value.AgentGrantID, domain.AgentDelegated
	case *machineRequest:
		installation = req(ctx).InstallationID
	}
	if info.InstallationID != "" && installation != info.InstallationID {
		return tok, oidc.ErrInvalidGrant().WithDescription("Agent installation mismatch")
	}
	binding, e := s.Service.Agents().AgentIssuance(info.Tx, &tok, installation, grantID, mode)
	if e != nil {
		return tok, agentProtocolError(ctx, e)
	}
	info.AgentBinding = binding
	if binding != nil && info.Resource != "" && (len(tok.Audiences) != 1 || tok.Audiences[0] != info.Resource) {
		return tok, oidc.ErrInvalidGrant().WithDescription("invalid Agent target resource")
	}
	return tok, nil
}
func (s *Storage) CreateAccessToken(ctx context.Context, r op.TokenRequest) (id string, exp time.Time, err error) {
	tok, e := s.requestToken(ctx, r, "")
	if e != nil {
		return "", exp, e
	}
	e = req(ctx).Tx.CreateToken(tok)
	if e == nil && req(ctx).OrganizationAdmission != nil {
		e = req(ctx).Tx.BindOrganizationToken(tok.ID, *req(ctx).OrganizationAdmission)
	}
	if e == nil && req(ctx).AgentBinding != nil {
		e = req(ctx).Tx.PutAgentToken(*req(ctx).AgentBinding)
		if e == nil {
			e = s.auditAgentIssuance(ctx, tok)
		}
	}
	if e == nil {
		req(ctx).recordIssued(tok)
	}
	return tok.ID, time.Unix(tok.Expires, 0), dependency(ctx, e)
}
func (s *Storage) CreateAccessAndRefreshTokens(ctx context.Context, r op.TokenRequest, current string) (id, newToken string, exp time.Time, err error) {
	t := req(ctx).Tx
	family := ""
	generation := int64(0)
	expires := s.Service.Now().Add(30 * 24 * time.Hour).Unix()
	var previous *domain.Refresh
	rotation, rotating := r.(*RefreshRequest)
	if rotating != (current != "") {
		return "", "", exp, domain.ErrUnauthenticated
	}
	if rotating {
		if rotation == nil {
			return "", "", exp, domain.ErrUnauthenticated
		}
		old, e := rotation.takeLocked(ctx, s.Service.Digest(req(ctx).App.ID, "refresh", current))
		if e != nil {
			return "", "", exp, e
		}
		if old.Expires <= s.Service.Now().Unix() {
			return "", "", exp, domain.ErrUnauthenticated
		}
		family = old.FamilyID
		generation = old.Generation + 1
		expires = old.Expires
		previous = &old
	} else {
		family = application.ID()
	}
	tok, e := s.requestToken(ctx, r, family)
	if e != nil {
		return "", "", exp, e
	}
	// Parameter/authorization rejection must not consume a still-valid refresh
	// token. Actual reuse is handled separately by TokenRequestByRefreshToken.
	if previous != nil {
		if e = t.ConsumeRefresh(*previous); e != nil {
			return "", "", exp, dependency(ctx, e)
		}
	}
	if current == "" {
		if e = t.CreateFamily(family, tok.ClientID, tok.SessionID, expires); e != nil {
			return "", "", exp, dependency(ctx, e)
		}
	}
	if e = t.CreateToken(tok); e != nil {
		return "", "", exp, dependency(ctx, e)
	}
	if proof := req(ctx).OrganizationAdmission; proof != nil {
		if e = t.BindOrganizationToken(tok.ID, *proof); e != nil {
			return "", "", exp, dependency(ctx, e)
		}
	}
	if req(ctx).AgentBinding != nil {
		if e = t.PutAgentToken(*req(ctx).AgentBinding); e != nil {
			return "", "", exp, dependency(ctx, e)
		}
		if e = s.auditAgentIssuance(ctx, tok); e != nil {
			return "", "", exp, dependency(ctx, e)
		}
	}
	newToken = secure.Random(32)
	data, _ := json.Marshal(&Request{OrganizationAdmission: req(ctx).OrganizationAdmission, AgentInstallationID: agentInstallation(req(ctx).AgentBinding), AgentGrantID: agentGrant(req(ctx).AgentBinding), ClientID: tok.ClientID, UserID: tok.UserID, SessionID: tok.SessionID, FamilyID: family, Scopes: tok.Scopes, Audiences: tok.Audiences, AMR: tok.AMR, AuthTime: tok.AuthTime, Epoch: tok.Epoch})
	refresh := domain.Refresh{Digest: s.Service.Digest(req(ctx).App.ID, "refresh", newToken), FamilyID: family, ClientID: tok.ClientID, Generation: generation, Expires: expires, Data: data}
	if e = t.CreateRefresh(refresh); e != nil {
		return "", "", exp, dependency(ctx, e)
	}
	req(ctx).recordIssued(tok)
	return tok.ID, newToken, time.Unix(tok.Expires, 0), nil
}
func (s *Storage) TokenRequestByRefreshToken(ctx context.Context, token string) (op.RefreshTokenRequest, error) {
	t := req(ctx).Tx
	digest := s.Service.Digest(req(ctx).App.ID, "refresh", token)
	r, e := t.Refresh(digest, false)
	if e != nil {
		return nil, e
	}
	if r.ClientID != req(ctx).ClientID {
		return nil, domain.ErrUnauthenticated
	}
	family := r.FamilyID
	revoked, e := t.LockFamily(family)
	if e != nil {
		return nil, dependency(ctx, e)
	}
	r, e = t.Refresh(digest, true)
	if e != nil {
		return nil, e
	}
	if r.Digest != digest || r.ClientID != req(ctx).ClientID || r.FamilyID != family {
		return nil, dependency(ctx, domain.ErrUnavailable)
	}
	if r.Used {
		if e = t.RevokeFamily(r.FamilyID); e != nil {
			return nil, dependency(ctx, e)
		}
		if e = t.Audit(domain.Audit{ID: application.ID(), AppID: req(ctx).App.ID, ActorID: r.ClientID, Action: "refresh.reuse", SubjectID: r.FamilyID, CreatedAt: s.Service.Now().UTC()}); e != nil {
			return nil, dependency(ctx, e)
		}
		return nil, domain.ErrUnauthenticated
	}
	if revoked || r.Expires <= s.Service.Now().Unix() {
		return nil, domain.ErrUnauthenticated
	}
	out := &RefreshRequest{owner: req(ctx), locked: r}
	if e = json.Unmarshal(r.Data, &out.Value); e != nil {
		return nil, dependency(ctx, e)
	}
	return out, nil
}
func (s *Storage) TerminateSession(ctx context.Context, user, client string) error {
	return domain.ErrForbidden /* browser logout is CSRF protected by Authova */
}
func (s *Storage) RevokeToken(ctx context.Context, token, user, clientID string) *oidc.Error {
	t := req(ctx).Tx
	if user != "" {
		tok, e := t.Token(token)
		if errors.Is(e, domain.ErrNotFound) {
			return nil
		}
		if e != nil {
			return oidc.ErrServerError().WithParent(dependency(ctx, e))
		}
		if tok.ClientID != clientID {
			return nil
		}
		if e = t.RevokeAccessToken(tok.ID); e != nil {
			return oidc.ErrServerError().WithParent(dependency(ctx, e))
		}
		return nil
	}
	r, e := t.Refresh(s.Service.Digest(req(ctx).App.ID, "refresh", token), false)
	if errors.Is(e, domain.ErrNotFound) {
		return nil
	}
	if e != nil {
		return oidc.ErrServerError().WithParent(dependency(ctx, e))
	}
	if r.ClientID != clientID {
		return nil
	}
	if e = t.RevokeFamily(r.FamilyID); e != nil {
		return oidc.ErrServerError().WithParent(dependency(ctx, e))
	}
	return nil
}
func (s *Storage) GetRefreshTokenInfo(ctx context.Context, clientID, token string) (string, string, error) {
	r, e := req(ctx).Tx.Refresh(s.Service.Digest(req(ctx).App.ID, "refresh", token), false)
	if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return "", "", dependency(ctx, e)
	}
	if e != nil || r.ClientID != clientID {
		return "", "", op.ErrInvalidRefreshToken
	}
	request := Request{}
	if e = json.Unmarshal(r.Data, &request); e != nil {
		return "", "", e
	}
	return request.UserID, r.FamilyID, nil
}
