package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type Storage struct{ Service *application.Service }

var _ op.Storage = (*Storage)(nil)

func (s *Storage) GetClientByClientID(ctx context.Context, id string) (op.Client, error) {
	c, e := req(ctx).Tx.Client(id)
	if e != nil {
		if !errors.Is(e, domain.ErrNotFound) {
			dependency(ctx, e)
		}
		return nil, e
	}
	a, e := req(ctx).Tx.App()
	if e != nil {
		return nil, dependency(ctx, e)
	}
	if c.Status != "active" || a.Status != "active" {
		return nil, domain.ErrForbidden
	}
	return &client{c, a, s.Service.Insecure}, nil
}
func (s *Storage) AuthorizeClientIDSecret(ctx context.Context, id, secret string) error {
	c, e := s.GetClientByClientID(ctx, id)
	if e != nil {
		return e
	}
	local := c.(*client)
	if !s.Service.Clients().ClientSecretMatches(req(ctx).App.ID, local.Client, secret) {
		return domain.ErrUnauthenticated
	}
	return nil
}
func (s *Storage) CreateAuthRequest(ctx context.Context, a *oidc.AuthRequest, user string) (op.AuthRequest, error) {
	c, e := req(ctx).Tx.Client(a.ClientID)
	if e != nil {
		return nil, e
	}
	if a.CodeChallenge == "" || a.CodeChallengeMethod != oidc.CodeChallengeMethodS256 || len(a.CodeChallenge) != 43 {
		return nil, oidc.ErrInvalidRequest().WithDescription("S256 PKCE required")
	}
	if len(a.State) > 512 || len(a.Nonce) > 512 {
		return nil, oidc.ErrInvalidRequest()
	}
	for _, sc := range a.Scopes {
		if !slices.Contains(c.Scopes, sc) {
			return nil, oidc.ErrInvalidScope()
		}
	}
	if slices.Contains(a.Prompt, oidc.PromptNone) {
		return nil, oidc.ErrLoginRequired()
	}
	if a.ResponseMode != "" && a.ResponseMode != oidc.ResponseModeQuery {
		return nil, oidc.ErrInvalidRequest()
	}
	aInfo, install, isAgent, agentErr := s.Service.Agents().AgentContext(req(ctx).Tx, a.ClientID, req(ctx).InstallationID, domain.AgentDelegated, "", a.Scopes, false)
	if agentErr != nil {
		if !errors.Is(agentErr, domain.ErrForbidden) && !errors.Is(agentErr, domain.ErrNotFound) {
			dependency(ctx, agentErr)
		}
		return nil, oidc.ErrInvalidRequest().WithDescription("Agent installation is not authorized")
	}
	if req(ctx).Resource != "" && (!isAgent || req(ctx).Resource != install.Resource) {
		return nil, oidc.ErrInvalidRequest().WithDescription("invalid target resource")
	}
	id := secure.Random(32)
	r := &Request{ID: id, ClientID: a.ClientID, RedirectURI: a.RedirectURI, State: a.State, Nonce: a.Nonce, Scopes: a.Scopes, Audiences: c.Audiences, CodeChallenge: a.CodeChallenge, CodeMethod: a.CodeChallengeMethod, ResponseMode: a.ResponseMode}
	// Only unconstrained, interactive OIDC requests can offer a recent
	// team login. Persist the decision inside the sealed authorization flow.
	r.AllowOrganizationLogin = !isAgent && !c.System && user == "" &&
		len(a.Prompt) == 0 && a.MaxAge == nil && a.IDTokenHint == "" && a.LoginHint == "" &&
		len(a.ACRValues) == 0 && a.RequestParam == "" &&
		slices.Contains(a.Scopes, "openid") && !slices.Contains(a.Scopes, "offline_access")
	if isAgent {
		r.AgentInstallationID = install.ID
		r.AgentGrantExpires = min(install.Expires, s.Service.Now().Unix()+aInfo.GrantTTL)
		r.Audiences = []string{install.Resource}
	}
	b, _ := json.Marshal(r)
	f := domain.Flow{ID: id, ClientID: a.ClientID, Data: b, Step: domain.StepChoose, Purpose: "authorize", Expires: s.Service.Now().Add(10 * time.Minute).Unix()}
	if e = req(ctx).Tx.PutFlow(f); e != nil {
		return nil, dependency(ctx, e)
	}
	return r, nil
}
func (s *Storage) AuthRequestByID(ctx context.Context, id string) (op.AuthRequest, error) {
	f, e := req(ctx).Tx.Flow(id, false)
	if e != nil {
		return nil, e
	}
	if f.Expires <= s.Service.Now().Unix() {
		return nil, domain.ErrExpired
	}
	if f.Completed && (f.Step != "complete" || f.Purpose != "authorize" || f.UserID == "" || f.SessionID == "") {
		return nil, domain.ErrForbidden
	}
	r := &Request{}
	if e = json.Unmarshal(f.Data, r); e != nil {
		return nil, dependency(ctx, e)
	}
	r.UserID, r.SessionID, r.Ready, r.AuthTime, r.MFATime, r.AMR = f.UserID, f.SessionID, f.Completed, f.AuthTime, f.MFATime, f.AMR
	return r, nil
}
func (s *Storage) AuthRequestByCode(ctx context.Context, code string) (op.AuthRequest, error) {
	c, e := req(ctx).Tx.Code(s.Service.Digest(req(ctx).App.ID, "code", code), true)
	if e != nil {
		return nil, e
	}
	if c.Used || c.Expires <= s.Service.Now().Unix() {
		return nil, domain.ErrUnauthenticated
	}
	return s.AuthRequestByID(ctx, c.FlowID)
}
func (s *Storage) SaveAuthCode(ctx context.Context, id, code string) error {
	f, e := req(ctx).Tx.Flow(id, true)
	if e != nil {
		return e
	}
	if !f.Completed || f.Step != "complete" || f.Purpose != "authorize" || f.UserID == "" || f.SessionID == "" || f.Expires <= s.Service.Now().Unix() {
		return domain.ErrForbidden
	}
	if !secure.Equal(f.CookieDigest, s.Service.Digest(req(ctx).App.ID, "flow-cookie", req(ctx).Cookie)) {
		return domain.ErrForbidden
	}
	proof, e := application.OrganizationProof(req(ctx).Tx, f.UserID, f.ClientID)
	if e != nil {
		return organizationProtocolError(ctx, e)
	}
	var request Request
	if e = json.Unmarshal(f.Data, &request); e != nil {
		return dependency(ctx, e)
	}
	request.OrganizationAdmission = proof
	f.Data, e = json.Marshal(request)
	if e != nil {
		return dependency(ctx, e)
	}
	if e = req(ctx).Tx.PutFlow(f); e != nil {
		return dependency(ctx, e)
	}
	return dependency(ctx, req(ctx).Tx.PutCode(domain.Code{Digest: s.Service.Digest(req(ctx).App.ID, "code", code), FlowID: id, Expires: s.Service.Now().Add(time.Minute).Unix()}))
}
func (s *Storage) DeleteAuthRequest(ctx context.Context, id string) error {
	f, e := req(ctx).Tx.Flow(id, true)
	if e != nil {
		return e
	}
	f.Expires = s.Service.Now().Unix()
	return dependency(ctx, req(ctx).Tx.PutFlow(f))
}
