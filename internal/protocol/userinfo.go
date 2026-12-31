package protocol

import (
	"context"
	"slices"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

func (p *Provider) readUserinfo(ctx context.Context, raw string) (*oidc.UserInfo, error) {
	j, err := parseAccessToken(raw)
	if err != nil {
		return nil, err
	}
	hint := accessHint(j)
	if hint == "" {
		return nil, domain.ErrUnauthenticated
	}
	r := req(ctx)
	scope, err := domain.AppScope(r.App.ID)
	if err != nil {
		return nil, err
	}
	tok, user, epoch, err := r.Userinfo.ReadUserinfo(ctx, scope, hint)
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
