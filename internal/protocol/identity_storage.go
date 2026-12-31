package protocol

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"slices"
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type parsedSigner struct {
	digest [32]byte
	key    key
}

// Token issuance and profile rewriting share only the parsed representation.
// Read the current authorization on every call, even within one transaction.
func (s *Storage) SigningKey(ctx context.Context) (op.SigningKey, error) {
	r := req(ctx)
	k, err := r.Tx.CurrentSigningKey()
	if err != nil {
		return nil, dependency(ctx, err)
	}
	if r.App.ID == "" || k.AppID != r.App.ID || k.ID == "" || !k.Current || k.RevokedAt != 0 {
		return nil, dependency(ctx, domain.ErrUnavailable)
	}
	digest := sha256.Sum256(k.Private)
	if cached := r.signer; cached != nil && cached.key.id == k.ID && cached.digest == digest {
		return cached.key, nil
	}
	priv, err := x509.ParsePKCS1PrivateKey(k.Private)
	if err != nil {
		return nil, dependency(ctx, err)
	}
	r.signer = &parsedSigner{digest: digest, key: key{id: k.ID, private: priv}}
	return r.signer.key, nil
}
func (s *Storage) SignatureAlgorithms(context.Context) ([]jose.SignatureAlgorithm, error) {
	return []jose.SignatureAlgorithm{jose.RS256}, nil
}
func (s *Storage) KeySet(ctx context.Context) ([]op.Key, error) {
	keys, e := req(ctx).Tx.VerificationKeys()
	if e != nil {
		return nil, dependency(ctx, e)
	}
	out := []op.Key{}
	for _, k := range keys {
		if k.RevokedAt != 0 || (!k.Current && k.Retire <= s.Service.Now().Unix()) {
			continue
		}
		p, e := x509.ParsePKCS1PrivateKey(k.Private)
		if e != nil {
			return nil, e
		}
		out = append(out, key{id: k.ID, public: &p.PublicKey})
	}
	return out, nil
}
func (s *Storage) SetUserinfoFromScopes(context.Context, *oidc.UserInfo, string, string, []string) error {
	return nil
}
func fillUser(info *oidc.UserInfo, u domain.User, scopes []string) {
	info.Subject = u.ID
	if slices.Contains(scopes, "profile") {
		info.Name = u.DisplayName
	}
	if slices.Contains(scopes, "email") && u.Email != "" {
		info.Email = u.Email
		info.EmailVerified = true
	}
	if slices.Contains(scopes, "phone") && u.Phone != "" {
		info.PhoneNumber = u.Phone
		info.PhoneNumberVerified = true
	}
}
func (s *Storage) SetUserinfoFromRequest(ctx context.Context, info *oidc.UserInfo, r op.IDTokenRequest, scopes []string) error {
	u, e := req(ctx).Tx.User(r.GetSubject(), false)
	if e != nil {
		return dependency(ctx, e)
	}
	fillUser(info, u, scopes)
	return nil
}
func (s *Storage) SetUserinfoFromToken(ctx context.Context, info *oidc.UserInfo, id, subject, origin string) error {
	tok, e := req(ctx).Tx.ActiveToken(id)
	if e != nil {
		return e
	}
	if tok.UserID == "" || tok.Subject != subject || !slices.Contains(tok.Scopes, "openid") {
		return domain.ErrForbidden
	}
	u, e := req(ctx).Tx.User(tok.UserID, false)
	if e != nil {
		return e
	}
	fillUser(info, u, tok.Scopes)
	return nil
}
func (s *Storage) SetIntrospectionFromToken(context.Context, *oidc.IntrospectionResponse, string, string, string) error {
	return domain.ErrForbidden /* handled by Authova to preserve dependency errors */
}
func (s *Storage) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return nil, nil
}
func (s *Storage) GetPrivateClaimsFromRequest(ctx context.Context, r op.TokenRequest, scopes []string) (map[string]any, error) {
	claims := map[string]any{"app_id": req(ctx).App.ID, "scope": strings.Join(r.GetScopes(), " "), "principal_type": "client"}
	switch v := r.(type) {
	case *Request:
		claims["sid"] = v.SessionID
		claims["principal_type"] = "user"
	case *RefreshRequest:
		claims["sid"] = v.Value.SessionID
		claims["principal_type"] = "user"
	}
	return claims, nil
}
func (s *Storage) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, domain.ErrForbidden
}
func (s *Storage) ValidateJWTProfileScopes(context.Context, string, []string) ([]string, error) {
	return nil, domain.ErrForbidden
}
func (s *Storage) Health(ctx context.Context) error { return s.Service.Store.Health(ctx) }
func (s *Storage) ClientCredentials(ctx context.Context, id, secret string) (op.Client, error) {
	if e := s.AuthorizeClientIDSecret(ctx, id, secret); e != nil {
		return nil, e
	}
	return s.GetClientByClientID(ctx, id)
}
func (s *Storage) ClientCredentialsTokenRequest(ctx context.Context, id string, scopes []string) (op.TokenRequest, error) {
	c, e := req(ctx).Tx.Client(id)
	if e != nil {
		return nil, e
	}
	for _, scope := range scopes {
		if !slices.Contains(c.Scopes, scope) || scope == "openid" || scope == "offline_access" {
			return nil, oidc.ErrInvalidScope()
		}
	}
	if len(scopes) == 0 {
		return nil, oidc.ErrInvalidScope()
	}
	return &machineRequest{client: id, scopes: scopes, audiences: c.Audiences}, nil
}

func organizationProtocolError(ctx context.Context, e error) error {
	if errors.Is(e, domain.ErrForbidden) || errors.Is(e, domain.ErrNotFound) {
		return oidc.ErrInvalidGrant().WithDescription("organization admission refused")
	}
	return dependency(ctx, e)
}
