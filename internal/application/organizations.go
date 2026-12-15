package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"slices"
	"strings"
	"time"
)

// OrganizationResult keeps directory identity distinct from the authentication realm.
type OrganizationResult struct {
	Organization domain.Organization `json:"organization"`
	App          domain.App          `json:"app"`
}

func (s *Service) CreateOrganization(ctx context.Context, token, name, slug, key, reason string) (result OrganizationResult, err error) {
	actor, e := s.Operator(ctx, token, true)
	if e != nil {
		return result, e
	}
	if actor.AppID != "" || actor.Role != "owner" || strings.Count(token, ".") == 2 {
		return result, domain.ErrForbidden
	}
	if strings.TrimSpace(name) == "" || len(name) > 200 || !slugPattern.MatchString(slug) || len(key) < 8 || len(key) > 128 || !ValidReason(reason) {
		return result, domain.ErrInvalid
	}
	// Namespace idempotency independently from existing App creation operations.
	key = s.Vault.Digest("organization-create-key", key)
	fp := s.Vault.Digest("organization-create", mustJSON([]string{name, slug, reason}))
	err = s.Store.Platform(ctx, true, func(p ports.PlatformTx) error {
		current, e := p.Operator(actor.ID, true)
		if e != nil {
			return e
		}
		m, e := p.ManagementSession(s.Vault.Digest("management-token", token))
		if e != nil {
			return e
		}
		if current.Status != "active" || current.Role != "owner" || current.AppID != "" || m.OperatorID != current.ID || m.Revoked || m.Expires <= s.Now().Unix() || m.MFATime < s.Now().Add(-10*time.Minute).Unix() {
			return domain.ErrForbidden
		}
		data, e := p.Idempotency(actor.ID, key, fp)
		if e == nil {
			return json.Unmarshal(data, &result)
		}
		if !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		o := domain.Organization{ID: ID(), Slug: slug, Name: strings.TrimSpace(name), IdentityAppID: ID(), Status: "pending_bootstrap", Version: 1}
		a := domain.App{ID: o.IdentityAppID, Key: strings.ReplaceAll(ID(), "-", ""), Slug: "org-" + strings.ReplaceAll(o.ID, "-", ""), Name: o.Name, Status: "active", Version: 1, CreatedAt: s.Now().UTC()}
		a.Issuer = s.BaseURL + "/a/" + a.Key
		k, e := s.NewSigningKey(a.ID)
		if e != nil {
			return e
		}
		if e = p.ProvisionApp(a, k, s.ManagementClient(a), audit("", actor.ID, "organization.realm_create", a.ID, reason)); e != nil {
			return e
		}
		if e = p.CreateOrganization(o); e != nil {
			return e
		}
		if e = p.Audit(audit("", actor.ID, "organization.create", o.ID, reason)); e != nil {
			return e
		}
		result = OrganizationResult{o, a}
		data, e = json.Marshal(result)
		if e != nil {
			return e
		}
		return p.PutIdempotency(actor.ID, key, fp, data, s.Now().Add(24*time.Hour).Unix())
	})
	return
}

// Directory writes are initially restricted to the explicit platform-owner
// support path. Organization membership never creates an App admin grant.
func (s *Service) ManageOrganization(ctx context.Context, token, id string, write bool, fn func(ports.AppTx, domain.Operator, domain.Organization) error) error {
	if strings.Count(token, ".") == 2 {
		return domain.ErrForbidden
	}
	actor, e := s.Operator(ctx, token, write)
	if e != nil {
		return e
	}
	if actor.AppID != "" || actor.Role != "owner" {
		return domain.ErrForbidden
	}
	var o domain.Organization
	if e = s.Store.Platform(ctx, false, func(p ports.PlatformTx) error { o, e = p.Organization(id, false); return e }); e != nil {
		return e
	}
	scope, e := domain.AppScope(o.IdentityAppID)
	if e != nil {
		return e
	}
	return s.Store.App(ctx, scope, write, func(t ports.AppTx) error {
		current, e := t.ManagementOperator(s.Vault.Digest("management-token", token), write)
		if e != nil {
			return e
		}
		if current.AppID != "" || current.Role != "owner" {
			return domain.ErrForbidden
		}
		now, e := t.Organization()
		if e != nil {
			return e
		}
		if now.ID != id {
			return domain.ErrNotFound
		}
		return fn(t, current, now)
	})
}
func (s *Service) ChangeOrganization(t ports.AppTx, actor domain.Operator, o domain.Organization, status string, version int64, reason string) (domain.Organization, error) {
	if !ValidReason(reason) || !slices.Contains([]string{"active", "disabled"}, status) {
		return o, domain.ErrInvalid
	}
	if o.Version != version {
		return o, domain.ErrConflict
	}
	if status == "active" {
		n, e := t.OrganizationOwnerCount()
		if e != nil {
			return o, e
		}
		if n < 1 {
			return o, domain.ErrConflict
		}
	}
	o.Status = status
	o.Version++
	if e := t.UpdateOrganization(o); e != nil {
		return o, e
	}
	return o, t.Audit(audit(o.IdentityAppID, actor.ID, "organization.update", o.ID, reason))
}
func (s *Service) SetOrganizationMember(t ports.AppTx, actor domain.Operator, o domain.Organization, user, role, status string, version int64, reason string) (domain.OrganizationMember, error) {
	return s.setMember(t, actor.ID, o, user, role, status, version, reason)
}
func (s *Service) setMember(t ports.AppTx, actor string, o domain.Organization, user, role, status string, version int64, reason string) (domain.OrganizationMember, error) {
	var out domain.OrganizationMember
	if !ValidReason(reason) || version < 0 || !slices.Contains([]string{"owner", "admin", "member"}, role) || !slices.Contains([]string{"active", "disabled"}, status) {
		return out, domain.ErrInvalid
	}
	u, e := t.User(user, false)
	if e != nil {
		return out, e
	}
	if u.Status != "active" && status == "active" {
		return out, domain.ErrConflict
	}
	old, e := t.OrganizationMember(user)
	if errors.Is(e, domain.ErrNotFound) {
		if version != 0 {
			return out, domain.ErrConflict
		}
		old = domain.OrganizationMember{ID: ID(), OrganizationID: o.ID, AppID: o.IdentityAppID, UserID: user}
	} else if e != nil {
		return out, e
	}
	if old.Version != version {
		return out, domain.ErrConflict
	}
	if o.Status == "active" && old.Role == "owner" && old.Status == "active" && (role != "owner" || status != "active") {
		n, e := t.OrganizationOwnerCount()
		if e != nil {
			return out, e
		}
		if n <= 1 {
			return out, domain.ErrConflict
		}
	}
	out = old
	out.Role = role
	out.Status = status
	out.Version++
	if e = t.PutOrganizationMember(out, version); e != nil {
		return out, e
	}
	return out, t.Audit(audit(o.IdentityAppID, actor, "organization.member_update", out.ID, reason))
}
func (s *Service) SetOrganizationAdmission(t ports.AppTx, actor domain.Operator, o domain.Organization, user, client, status string, version int64, reason string) (domain.OrganizationClientAdmission, error) {
	return s.setAdmission(t, actor.ID, o, user, client, status, version, reason)
}
func (s *Service) setAdmission(t ports.AppTx, actor string, o domain.Organization, user, client, status string, version int64, reason string) (domain.OrganizationClientAdmission, error) {
	var out domain.OrganizationClientAdmission
	if !ValidReason(reason) || version < 0 || !slices.Contains([]string{"active", "revoked"}, status) {
		return out, domain.ErrInvalid
	}
	m, e := t.OrganizationMember(user)
	if e != nil {
		return out, e
	}
	c, e := t.Client(client)
	if e != nil {
		return out, e
	}
	if c.System || !slices.Contains(c.Grants, "authorization_code") {
		return out, domain.ErrForbidden
	}
	old, e := t.OrganizationAdmission(m.ID, client)
	if errors.Is(e, domain.ErrNotFound) {
		if version != 0 {
			return out, domain.ErrConflict
		}
		old = domain.OrganizationClientAdmission{ID: ID(), OrganizationID: o.ID, AppID: o.IdentityAppID, MemberID: m.ID, ClientID: client}
	} else if e != nil {
		return out, e
	}
	if old.Version != version {
		return out, domain.ErrConflict
	}
	out = old
	out.Status = status
	out.Version++
	if e = t.PutOrganizationAdmission(out, version); e != nil {
		return out, e
	}
	return out, t.Audit(audit(o.IdentityAppID, actor, "organization.admission_update", out.ID, reason))
}

// OrganizationProof is internal, never accepted from an RP or request body.
// Nil means the App has no organization, not an organization admission allow.
func OrganizationProof(t ports.AppTx, user, client string) (*domain.OrganizationAdmission, error) {
	o, e := t.Organization()
	if errors.Is(e, domain.ErrNotFound) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	a, e := t.App()
	if e != nil {
		return nil, e
	}
	u, e := t.User(user, false)
	if e != nil {
		return nil, e
	}
	c, e := t.Client(client)
	if e != nil {
		return nil, e
	}
	// The reserved Authova Console still uses explicit App admin + MFA checks;
	// directory membership never authorizes this management client.
	if c.System {
		return nil, nil
	}
	if _, e = t.AgentByClient(client); e == nil {
		return nil, domain.ErrForbidden
	} else if !errors.Is(e, domain.ErrNotFound) {
		return nil, e
	}

	m, e := t.OrganizationMember(user)
	if errors.Is(e, domain.ErrNotFound) {
		return nil, domain.ErrForbidden
	}
	if e != nil {
		return nil, e
	}
	g, e := t.OrganizationAdmission(m.ID, client)
	if errors.Is(e, domain.ErrNotFound) {
		return nil, domain.ErrForbidden
	}
	if e != nil {
		return nil, e
	}
	proof, e := domain.AdmitOrganizationMember(o, a, u, c, m, g)
	if e != nil {
		return nil, e
	}
	return &proof, nil
}

func ProtectOrganizationOwner(t ports.AppTx, user string) error {
	o, e := t.Organization()
	if errors.Is(e, domain.ErrNotFound) {
		return nil
	}
	if e != nil {
		return e
	}
	if o.Status != "active" {
		return nil
	}
	m, e := t.OrganizationMember(user)
	if errors.Is(e, domain.ErrNotFound) {
		return nil
	}
	if e != nil {
		return e
	}
	if m.Role == "owner" && m.Status == "active" {
		n, e := t.OrganizationOwnerCount()
		if e != nil {
			return e
		}
		if n <= 1 {
			return domain.ErrConflict
		}
	}
	return nil
}
