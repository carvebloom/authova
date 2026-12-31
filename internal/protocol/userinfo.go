package protocol

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/carvebloom/authova/internal/domain"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

func (p *Provider) readUserinfo(ctx context.Context, raw string) (*oidc.UserInfo, error) {
	if len(raw) == 0 || len(raw) > 16384 {
		return nil, domain.ErrUnauthenticated
	}
	j, err := jose.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil || len(j.Signatures) != 1 {
		return nil, domain.ErrUnauthenticated
	}
	header := j.Signatures[0].Header
	if header.KeyID == "" || header.ExtraHeaders[jose.HeaderType] != "at+jwt" {
		return nil, domain.ErrUnauthenticated
	}
	// The untrusted ID selects one indexed row, never the account or scopes.
	var hint struct {
		ID string `json:"jti"`
	}
	if json.Unmarshal(j.UnsafePayloadWithoutVerification(), &hint) != nil || hint.ID == "" || len(hint.ID) > 128 {
		return nil, domain.ErrUnauthenticated
	}
	r := req(ctx)
	scope, err := domain.AppScope(r.App.ID)
	if err != nil {
		return nil, err
	}
	tok, user, epoch, err := r.Userinfo.ReadUserinfo(ctx, scope, hint.ID)
	if err != nil {
		return nil, err
	}
	c, err := p.cachedVerify(ctx, j, epoch)
	if err != nil {
		return nil, err
	}
	if c.Principal != "user" || tok.Revoked || tok.ID != c.ID || c.Subject != tok.Subject ||
		tok.UserID != user.ID || user.ID != c.Subject || user.AppID != scope.ID() || user.Status != "active" ||
		c.ClientID != tok.ClientID || c.SessionID != tok.SessionID || c.Expires != tok.Expires ||
		!slices.Contains(tok.Scopes, "openid") {
		return nil, domain.ErrUnauthenticated
	}
	info := &oidc.UserInfo{}
	fillUser(info, user, tok.Scopes)
	return info, nil
}
