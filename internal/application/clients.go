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
	"github.com/carvebloom/authova/internal/endpoint"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func (s ClientsService) CreateClient(ctx context.Context, token string, scope domain.Scope, c domain.Client, key string) (result domain.Client, secret string, err error) {
	if c.OrganizationID != "" || c.System || c.SecretDigest != "" || c.PreviousSecretDigest != "" || c.PreviousSecretExpires != 0 || !validClient(c, s.insecure) {
		return domain.Client{}, "", domain.ErrInvalid
	}
	if c.RedirectURIs == nil {
		c.RedirectURIs = []string{}
	}
	if c.IntrospectionAudiences == nil {
		c.IntrospectionAudiences = []string{}
	}

	c.ID = ID()
	c.AppID = scope.ID()
	c.ClientID = "avc_" + strings.ToLower(strings.ReplaceAll(ID(), "-", ""))[:26]
	c.Status = "active"
	c.Version = 1
	c.CreatedAt = s.deps.Now().UTC()
	if c.Kind == "confidential" {
		secret = secure.Random(32)
		c.SecretDigest = s.deps.Digest(scope.ID(), "client-secret", secret)
	}
	fp := s.deps.Digest(scope.ID(), "idem-client", mustJSON(struct{ Client domain.Client }{cWithoutIDs(c)}))
	var replay struct {
		Client domain.Client `json:"client"`
		Secret string        `json:"client_secret,omitempty"`
	}
	err = s.deps.AppManage(ctx, token, scope, ManagementAccess{Write: true, Private: false}, func(t ports.AppTx, o domain.Operator) error {
		if key != "" {
			key = s.deps.Digest(scope.ID(), "idempotency-actor", o.ID+":"+key)
			b, e := t.Idempotency(key, fp)
			if e == nil {
				if e = json.Unmarshal(b, &replay); e != nil {
					return e
				}
				result, secret = replay.Client, replay.Secret
				return nil
			}
			if !errors.Is(e, domain.ErrNotFound) {
				return e
			}
		}
		if e := t.PutClient(c); e != nil {
			return e
		}
		if e := t.Audit(audit(s.deps, scope.ID(), o.ID, "client.create", c.ClientID)); e != nil {
			return e
		}
		result = c
		if key != "" {
			replay.Client, replay.Secret = c, secret
			b, e := json.Marshal(replay)
			if e != nil {
				return e
			}
			return t.PutIdempotency(key, fp, b, s.deps.Now().Add(10*time.Minute).Unix())
		}
		return nil
	})
	if err != nil {
		return domain.Client{}, "", err
	}
	return result, secret, nil
}

func cWithoutIDs(c domain.Client) domain.Client {
	c.ID = ""
	c.AppID = ""
	c.ClientID = ""
	c.SecretDigest = ""
	c.PreviousSecretDigest = ""
	c.PreviousSecretExpires = 0
	c.Status = ""
	c.Version = 0
	c.CreatedAt = time.Time{}
	return c
}

func validClient(c domain.Client, insecure bool) bool {
	if c.Name == "" || len(c.Name) > 200 || (c.Kind != "public" && c.Kind != "confidential") || len(c.Scopes) == 0 || len(c.Scopes) > 32 || len(c.Audiences) == 0 || len(c.Audiences) > 16 || len(c.RedirectURIs) > 16 {
		return false
	}
	if c.Kind == "public" && (len(c.IntrospectionAudiences) > 0 || slices.Contains(c.Grants, "client_credentials")) {
		return false
	}
	for _, g := range c.Grants {
		if !slices.Contains([]string{"authorization_code", "refresh_token", "client_credentials"}, g) {
			return false
		}
	}
	for _, raw := range c.RedirectURIs {
		if !endpoint.ValidRedirect(raw, insecure) {
			return false
		}
	}
	for _, a := range append(append([]string{}, c.Audiences...), c.IntrospectionAudiences...) {
		u, e := url.Parse(a)
		if e != nil || u.Scheme == "" {
			return false
		}
		if strings.HasPrefix(a, "urn:authova:management:") {
			return false
		}
	}
	for _, sc := range c.Scopes {
		if sc == "" || strings.ContainsAny(sc, " \r\n\t") {
			return false
		}
	}
	return len(c.Grants) > 0
}

// ClientSecretMatches is shared by token, revoke and introspection endpoints.
// Rotation changes credential acceptance, not already-issued token lifetimes.
func (s ClientsService) ClientSecretMatches(app string, c domain.Client, secret string) bool {
	if secret == "" || len(secret) > 4096 || c.Kind != "confidential" {
		return false
	}
	digest := s.deps.Digest(app, "client-secret", secret)
	current := secure.Equal(c.SecretDigest, digest)
	previous := secure.Equal(c.PreviousSecretDigest, digest)
	return current || (previous && c.PreviousSecretDigest != "" && c.PreviousSecretExpires > s.deps.Now().Unix())
}

func (s ClientsService) RotateClientSecret(t clientEditor, actor domain.Operator, app, id string, version, grace int64, reason string) (domain.Client, string, error) {
	if !ValidReason(reason) || grace < 0 || grace > 86400 {
		return domain.Client{}, "", domain.ErrInvalid
	}
	if _, e := agentClientManagement(t, actor, id); e != nil {
		return domain.Client{}, "", e
	}
	c, e := t.LockClient(id)
	if e != nil {
		return c, "", e
	}
	if c.System || c.Kind != "confidential" || c.Status != "active" {
		return c, "", domain.ErrForbidden
	}
	now := s.deps.Now()
	if c.Version != version || c.PreviousSecretExpires > now.Unix() {
		return c, "", domain.ErrConflict
	}
	secret := secure.Random(32)
	c.PreviousSecretDigest = ""
	c.PreviousSecretExpires = 0
	if grace > 0 {
		c.PreviousSecretDigest = c.SecretDigest
		c.PreviousSecretExpires = now.Add(time.Duration(grace) * time.Second).Unix()
	}
	c.SecretDigest = s.deps.Digest(app, "client-secret", secret)
	c.Version++
	if e = t.PutClient(c); e != nil {
		return c, "", e
	}
	if e = t.Audit(audit(s.deps, app, actor.ID, "client.secret_rotate", id, reason)); e != nil {
		return c, "", e
	}
	return c, secret, nil
}

func (s ClientsService) RevokePreviousClientSecret(t clientEditor, actor domain.Operator, app, id string, version int64, reason string) (domain.Client, error) {
	if !ValidReason(reason) {
		return domain.Client{}, domain.ErrInvalid
	}
	if _, e := agentClientManagement(t, actor, id); e != nil {
		return domain.Client{}, e
	}
	c, e := t.LockClient(id)
	if e != nil {
		return c, e
	}
	if c.System || c.Kind != "confidential" {
		return c, domain.ErrForbidden
	}
	if c.Version != version {
		return c, domain.ErrConflict
	}
	c.PreviousSecretDigest = ""
	c.PreviousSecretExpires = 0
	c.Version++
	if e = t.PutClient(c); e != nil {
		return c, e
	}
	return c, t.Audit(audit(s.deps, app, actor.ID, "client.previous_secret_revoke", id, reason))
}
