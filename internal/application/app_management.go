package application

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)

func (s *Service) CreateApp(ctx context.Context, token, name, slug string, idem ...string) (a domain.App, e error) {
	o, e := s.Platform().Operator(ctx, token, true)
	if e != nil {
		return a, e
	}
	if o.AppID != "" {
		return a, domain.ErrForbidden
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
	k, e := s.Signing().NewSigningKey(a.ID)
	if e != nil {
		return a, e
	}
	e = s.Store.Platform(ctx, true, func(t ports.PlatformTx) error {
		if _, err := s.Platform().RequireWriter(t, token, o.ID); err != nil {
			return err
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

func mustJSON(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}
