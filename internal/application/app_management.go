package application

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

func (s *Service) NewSigningKey(app string) (domain.SigningKey, error) {
	k, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		return domain.SigningKey{}, e
	}
	return domain.SigningKey{ID: ID(), AppID: app, Private: x509.MarshalPKCS1PrivateKey(k), Current: true, Created: s.Now().Unix()}, nil
}

var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)

func (s *Service) CreateApp(ctx context.Context, token, name, slug string, idem ...string) (a domain.App, e error) {
	o, e := s.Platform().Operator(ctx, token, true)
	if e != nil {
		return a, e
	}
	if strings.TrimSpace(name) == "" || len(name) > 200 || !slugPattern.MatchString(slug) {
		return a, domain.ErrInvalid
	}
	key := ""
	if len(idem) > 0 {
		key = idem[0]
	}
	fingerprint := s.Vault.Digest("app-create", name+"\x00"+slug)
	if key != "" {
		found := false
		e = s.Store.Platform(ctx, false, func(t ports.PlatformTx) error {
			data, err := t.Idempotency(o.ID, key, fingerprint)
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			return json.Unmarshal(data, &a)
		})
		if e != nil || found {
			return a, e
		}
	}

	a = domain.App{ID: ID(), Key: strings.ToLower(strings.ReplaceAll(ID(), "-", "")), Name: name, Slug: slug, Status: "active", Version: 1, CreatedAt: s.Now().UTC()}
	a.Issuer = s.BaseURL + "/a/" + a.Key
	k, e := s.NewSigningKey(a.ID)
	if e != nil {
		return a, e
	}
	e = s.Store.Platform(ctx, true, func(t ports.PlatformTx) error {
		current, e := t.Operator(o.ID, true)
		if e != nil {
			return e
		}
		if current.Status != "active" || current.Role == "auditor" {
			return domain.ErrForbidden
		}
		if key != "" {
			data, err := t.Idempotency(o.ID, key, fingerprint)
			if err == nil {
				return json.Unmarshal(data, &a)
			}
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
		}
		if err := t.ProvisionApp(a, k, s.ManagementClient(a), audit("", o.ID, "app.create", a.ID)); err != nil {
			return err
		}
		if key != "" {
			data, _ := json.Marshal(a)
			return t.PutIdempotency(o.ID, key, fingerprint, data, s.Now().Add(24*time.Hour).Unix())
		}
		return nil
	})
	return
}

// AppManage is the narrow, audited platform support path; auditors see metadata only.
// The current session and operator are rechecked in the App transaction.
func (s *Service) AppManage(ctx context.Context, token string, scope domain.Scope, write, private bool, fn func(ports.AppTx, domain.Operator) error) error {
	return s.manage(ctx, token, scope, write, private, false, fn)
}
func (s *Service) ManageOperations(ctx context.Context, token string, scope domain.Scope, write bool, fn func(ports.AppTx, domain.Operator) error) error {
	return s.manage(ctx, token, scope, write, true, true, fn)
}
func (s *Service) manage(ctx context.Context, token string, scope domain.Scope, write, private, operations bool, fn func(ports.AppTx, domain.Operator) error) error {
	if token == "" {
		return domain.ErrUnauthenticated
	}
	return s.Store.App(ctx, scope, write, func(t ports.AppTx) error {
		var o domain.Operator
		var e error
		if strings.Count(token, ".") == 2 {
			a, err := t.App()
			if err != nil {
				return err
			}
			o, e = s.appOperator(t, a, token, write)
		} else {
			o, e = t.ManagementOperator(s.Vault.Digest("management-token", token), write)
		}
		if e != nil {
			return e
		}
		if write && o.Role == "auditor" {
			return domain.ErrForbidden
		}
		if private && o.Role == "auditor" && o.AppID == "" {
			return domain.ErrForbidden
		}
		if write && !operations {
			if e := s.Accounts().allowed(t, o, "management"); e != nil {
				return e
			}
		}
		return fn(t, o)
	})
}

func (s *Service) CreateClient(ctx context.Context, token string, scope domain.Scope, c domain.Client, key string) (result domain.Client, secret string, err error) {
	if c.System || c.SecretDigest != "" || c.PreviousSecretDigest != "" || c.PreviousSecretExpires != 0 || !validClient(c, s.Insecure) {
		return c, "", domain.ErrInvalid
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
	c.CreatedAt = s.Now().UTC()
	if c.Kind == "confidential" {
		secret = secure.Random(32)
		c.SecretDigest = s.Digest(scope.ID(), "client-secret", secret)
	}
	fp := s.Digest(scope.ID(), "idem-client", mustJSON(struct{ Client domain.Client }{cWithoutIDs(c)}))
	var replay struct {
		Client domain.Client `json:"client"`
		Secret string        `json:"client_secret,omitempty"`
	}
	err = s.AppManage(ctx, token, scope, true, false, func(t ports.AppTx, o domain.Operator) error {
		if key != "" {
			key = s.Digest(scope.ID(), "idempotency-actor", o.ID+":"+key)
		}
		if key != "" {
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
		if e := t.Audit(audit(scope.ID(), o.ID, "client.create", c.ClientID)); e != nil {
			return e
		}
		result = c
		if key != "" {
			b, _ := json.Marshal(struct {
				Client domain.Client `json:"client"`
				Secret string        `json:"client_secret,omitempty"`
			}{c, secret})
			return t.PutIdempotency(key, fp, b, s.Now().Add(10*time.Minute).Unix())
		}
		return nil
	})
	return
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
func mustJSON(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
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
		u, e := url.Parse(raw)
		if e != nil || u.Host == "" || u.Fragment != "" || u.User != nil || (u.Scheme != "https" && !(insecure && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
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

func (s *Service) ValidateClient(c domain.Client) bool { return validClient(c, s.Insecure) }
