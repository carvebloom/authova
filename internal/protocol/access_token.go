package protocol

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

type accessClaims struct {
	AgentID        string      `json:"agent_id"`
	InstallationID string      `json:"installation_id"`
	GrantID        string      `json:"grant_id"`
	TenantID       string      `json:"tenant_id"`
	AgentMode      string      `json:"agent_mode"`
	Actor          *agentActor `json:"act"`
	Issuer         string      `json:"iss"`
	Subject        string      `json:"sub"`
	Audience       []string    `json:"aud"`
	Expires        int64       `json:"exp"`
	Issued         int64       `json:"iat"`
	ID             string      `json:"jti"`
	ClientID       string      `json:"client_id"`
	Scope          string      `json:"scope"`
	Principal      string      `json:"principal_type"`
	SessionID      string      `json:"sid"`
}

func (p *Provider) verify(ctx context.Context, token string) (accessClaims, error) {
	var c accessClaims
	if len(token) > 16384 {
		return c, domain.ErrUnauthenticated
	}
	j, e := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.RS256})
	if e != nil || len(j.Signatures) != 1 {
		return c, domain.ErrUnauthenticated
	}
	h := j.Signatures[0].Header
	if h.ExtraHeaders[jose.HeaderType] != "at+jwt" || h.KeyID == "" {
		return c, domain.ErrUnauthenticated
	}
	keys, e := req(ctx).Tx.VerificationKeys()
	if e != nil {
		return c, dependency(ctx, e)
	}
	for _, k := range keys {
		if k.RevokedAt != 0 || k.ID != h.KeyID || (!k.Current && k.Retire <= p.service.Now().Unix()) {
			continue
		}
		priv, e := x509.ParsePKCS1PrivateKey(k.Private)
		if e != nil {
			return c, dependency(ctx, e)
		}
		b, e := j.Verify(&priv.PublicKey)
		if e != nil {
			return c, domain.ErrUnauthenticated
		}
		if e = json.Unmarshal(b, &c); e != nil {
			return c, domain.ErrUnauthenticated
		}
		if c.Issuer != req(ctx).App.Issuer || c.Expires <= p.service.Now().Unix() || c.Issued > p.service.Now().Add(30*time.Second).Unix() || c.Subject == "" || c.ID == "" || len(c.Audience) == 0 || c.ClientID == "" || !slices.Contains([]string{"user", "client"}, c.Principal) {
			return c, domain.ErrUnauthenticated
		}
		return c, nil
	}
	return c, domain.ErrUnauthenticated
}
func (p *Provider) introspect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, secret, ok := r.BasicAuth()
	id, _ = url.QueryUnescape(id)
	secret, _ = url.QueryUnescape(secret)
	if !ok {
		failure(w, 401, "invalid_client")
		return
	}
	raw := r.Form.Get("token")
	hint := ""
	var signed *jose.JSONWebSignature
	if len(raw) <= 16384 {
		if parsed, e := jose.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256}); e == nil {
			signed = parsed
			var c accessClaims
			if json.Unmarshal(parsed.UnsafePayloadWithoutVerification(), &c) == nil {
				hint = c.ID
			}
		}
	}
	var client domain.Client
	var tok domain.TokenState
	var live bool
	var e error
	if reader := req(ctx).Introspection; reader != nil {
		scope, err := domain.AppScope(req(ctx).App.ID)
		if err != nil {
			dependency(ctx, err)
			return
		}
		client, tok, live, e = reader.ReadIntrospection(ctx, scope, id, hint)
	} else {
		client, tok, live, e = req(ctx).Tx.IntrospectionState(id, hint)
	}
	if e != nil {
		if !errors.Is(e, domain.ErrNotFound) {
			dependency(ctx, e)
		}
		failure(w, 401, "invalid_client")
		return
	}
	if client.AppID != req(ctx).App.ID || client.ClientID != id || client.Status != "active" || client.Kind != "confidential" || !p.service.Clients().ClientSecretMatches(req(ctx).App.ID, client, secret) {
		failure(w, 401, "invalid_client")
		return
	}
	if len(client.IntrospectionAudiences) == 0 {
		failure(w, 403, "unauthorized_client")
		return
	}
	inactive := func() {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]bool{"active": false})
	}
	// The authenticated caller and authoritative snapshot already establish an
	// inactive token. Untrusted jti/kid must not trigger key loading in that case.
	if !live {
		inactive()
		return
	}
	claims, e := p.cachedVerify(ctx, signed, tok.KeyEpoch)
	if e != nil {
		inactive()
		return
	}
	if !tokenStateMatches(claims, tok) {
		inactive()
		return
	}
	allowed := false
	for _, audience := range claims.Audience {
		if slices.Contains(client.IntrospectionAudiences, audience) {
			allowed = true
		}
	}
	if !allowed {
		inactive()
		return
	}
	// Preserve the original transaction adapter contract: only the optional
	// atomic reader guarantees that the MFA proof is already in its snapshot.
	if req(ctx).Introspection == nil && tok.RequiresMFA && tok.UserID != "" {
		session, err := req(ctx).Tx.Session(tok.SessionID, false)
		if err != nil {
			dependency(ctx, err)
			return
		}
		if session.ID != tok.SessionID || session.UserID != tok.UserID || session.MFATime <= 0 {
			inactive()
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{"active": true, "sub": claims.Subject, "client_id": claims.ClientID, "aud": claims.Audience, "iss": claims.Issuer, "exp": tok.Expires, "iat": claims.Issued, "jti": tok.ID, "scope": claims.Scope, "token_type": "Bearer", "principal_type": claims.Principal, "app_id": req(ctx).App.ID}
	if tok.Agent != nil {
		addAgentClaims(out, *tok.Agent)
	}
	json.NewEncoder(w).Encode(out)
}

func (p *Provider) userinfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if req(ctx).Userinfo != nil {
		info, err := p.readUserinfo(ctx, token)
		if err != nil {
			if !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrUnauthenticated) {
				dependency(ctx, err)
			}
			failure(w, 401, "invalid_token")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(info)
		return
	}
	c, e := p.verify(ctx, token)
	if e != nil {
		failure(w, 401, "invalid_token")
		return
	}
	info := &oidc.UserInfo{}
	if e = p.storage.SetUserinfoFromToken(ctx, info, c.ID, c.Subject, ""); e != nil {
		if !errors.Is(e, domain.ErrForbidden) && !errors.Is(e, domain.ErrNotFound) {
			dependency(ctx, e)
		}
		failure(w, 401, "invalid_token")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(info)
}
func (p *Provider) revoke(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, secret, basic := r.BasicAuth()
	id, _ = url.QueryUnescape(id)
	secret, _ = url.QueryUnescape(secret)
	if basic {
		if p.storage.AuthorizeClientIDSecret(ctx, id, secret) != nil {
			failure(w, 401, "invalid_client")
			return
		}
	} else {
		id = r.Form.Get("client_id")
		client, e := req(ctx).Tx.Client(id)
		if e != nil && !errors.Is(e, domain.ErrNotFound) {
			dependency(ctx, e)
		}
		if e != nil || client.Kind != "public" {
			failure(w, 401, "invalid_client")
			return
		}
	}

	token := r.Form.Get("token")
	if c, e := p.verify(ctx, token); e == nil {
		if c.ClientID == id {
			tok, e := req(ctx).Tx.Token(c.ID)
			if e == nil {
				dependency(ctx, req(ctx).Tx.RevokeAccessToken(tok.ID))
			} else if !errors.Is(e, domain.ErrNotFound) {
				dependency(ctx, e)
			}
		}
	} else {
		p.storage.RevokeToken(ctx, token, "", id)
	}
	w.WriteHeader(200)
}
