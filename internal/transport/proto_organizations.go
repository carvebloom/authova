package transport

import (
	"context"
	v1 "github.com/carvebloom/authova/api/authova/v1"
	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/protojsoncompat"
	"net/http"
)

type organizationService struct{ server *Server }

var _ v1.OrganizationsHTTPServer = (*organizationService)(nil)

func (s *organizationService) authorize(ctx context.Context, write bool) (context.Context, *http.Request, error) {
	ctx, r, o, e := (&inventoryService{s.server}).authorize(ctx, write)
	if e != nil {
		return ctx, r, e
	}
	if o.AppID != "" || o.Role != "owner" {
		return ctx, r, domain.ErrForbidden
	}
	if err, ok := r.Context().Value(queryDecodeError{}).(error); ok {
		return ctx, r, err
	}
	if write {
		if e, ok := r.Context().Value(bodyDecodeError{}).(error); ok {
			return ctx, r, e
		}
	}
	return ctx, r, nil
}
func (s *organizationService) call(ctx context.Context, id string, write bool, fn func(ports.AppTx, domain.Operator, domain.Organization) error) error {
	ctx, r, e := s.authorize(ctx, write)
	if e != nil {
		return e
	}
	return s.server.Service.Organizations().ManageOrganization(ctx, bearer(r), id, write, fn)
}
func (s *organizationService) CreateOrganization(ctx context.Context, in *v1.CreateOrganizationRequest) (*v1.OrganizationResult, error) {
	ctx, r, e := s.authorize(ctx, true)
	if e != nil {
		return nil, e
	}
	b := in.GetBody()
	if b == nil || (b.ShareRealmWith != nil && b.GetShareRealmWith() == "") {
		return nil, domain.ErrInvalid
	}
	result, e := s.server.Service.Organizations().CreateOrganization(ctx, bearer(r), application.CreateOrganizationInput{
		Name: b.GetName(), Slug: b.GetSlug(), IdempotencyKey: in.GetIdempotencyKey(),
		Reason: b.GetReason(), ShareRealmWith: b.GetShareRealmWith(),
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationResult)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func (s *organizationService) GetOrganization(ctx context.Context, in *v1.GetOrganizationRequest) (*v1.OrganizationResult, error) {
	var result application.OrganizationResult
	e := s.call(ctx, in.GetOrganizationId(), false, func(t ports.AppTx, _ domain.Operator, o domain.Organization) error {
		a, e := t.App()
		result = application.OrganizationResult{Organization: o, App: a}
		return e
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationResult)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func organizationLimit(n int64) int {
	if n <= 0 || n > 100 {
		return 50
	}
	return int(n)
}
func (s *organizationService) ListOrganizations(ctx context.Context, in *v1.ListOrganizationsRequest) (*v1.OrganizationPage, error) {
	ctx, _, e := s.authorize(ctx, false)
	if e != nil {
		return nil, e
	}
	result, e := s.server.Service.Organizations().ListOrganizations(ctx, in.GetCursor(), organizationLimit(in.GetLimit()), in.GetSearch(), in.GetActiveOnly())
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationPage)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func (s *organizationService) ChangeOrganization(ctx context.Context, in *v1.ChangeOrganizationRequest) (*v1.Organization, error) {
	var result domain.Organization
	e := s.call(ctx, in.GetOrganizationId(), true, func(t ports.AppTx, a domain.Operator, o domain.Organization) error {
		b := in.GetBody()
		if b == nil || b.ConfigVersion == nil {
			return domain.ErrInvalid
		}
		var e error
		result, e = s.server.Service.Organizations().ChangeOrganization(t, a, o, b.GetStatus(), b.GetConfigVersion(), b.GetReason())
		return e
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.Organization)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func (s *organizationService) ListOrganizationMembers(ctx context.Context, in *v1.ListOrganizationMembersRequest) (*v1.OrganizationMemberPage, error) {
	var result struct {
		domain.Page[domain.OrganizationMember]
		Client     string                                `json:"admission_client_id,omitempty"`
		Admissions *[]domain.OrganizationClientAdmission `json:"admissions,omitempty"`
	}
	e := s.call(ctx, in.GetOrganizationId(), false, func(t ports.AppTx, _ domain.Operator, _ domain.Organization) error {
		n := organizationLimit(in.GetLimit())
		rows, e := t.OrganizationMembers(in.GetCursor(), n+1)
		if e != nil {
			return e
		}
		result.Page = domain.PageFromRows(rows, n, func(m domain.OrganizationMember) string { return m.ID })
		if client := in.GetClientId(); client != "" {
			c, err := t.Client(client)
			if err != nil {
				return err
			}
			if c.System || (c.OrganizationID != "" && c.OrganizationID != in.GetOrganizationId()) {
				return domain.ErrForbidden
			}
			grants, err := t.ProjectAdmissions(client, result.Items)
			if err != nil {
				return err
			}
			result.Client, result.Admissions = client, &grants
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationMemberPage)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func (s *organizationService) GetOrganizationMember(ctx context.Context, in *v1.GetOrganizationMemberRequest) (*v1.OrganizationMember, error) {
	var result domain.OrganizationMember
	e := s.call(ctx, in.GetOrganizationId(), false, func(t ports.AppTx, _ domain.Operator, _ domain.Organization) error {
		var e error
		result, e = t.OrganizationMember(in.GetUserId())
		return e
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationMember)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func (s *organizationService) SetOrganizationMember(ctx context.Context, in *v1.SetOrganizationMemberRequest) (*v1.OrganizationMember, error) {
	var result domain.OrganizationMember
	e := s.call(ctx, in.GetOrganizationId(), true, func(t ports.AppTx, a domain.Operator, o domain.Organization) error {
		b := in.GetBody()
		if b == nil || b.ConfigVersion == nil {
			return domain.ErrInvalid
		}
		var e error
		result, e = s.server.Service.Organizations().SetOrganizationMember(t, a, o, in.GetUserId(), b.GetRole(), b.GetStatus(), b.GetConfigVersion(), b.GetReason())
		return e
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationMember)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func (s *organizationService) GetOrganizationAdmission(ctx context.Context, in *v1.GetOrganizationAdmissionRequest) (*v1.OrganizationClientAdmission, error) {
	var result domain.OrganizationClientAdmission
	e := s.call(ctx, in.GetOrganizationId(), false, func(t ports.AppTx, _ domain.Operator, _ domain.Organization) error {
		m, e := t.OrganizationMember(in.GetUserId())
		if e != nil {
			return e
		}
		result, e = t.OrganizationAdmission(m.ID, in.GetClientId())
		return e
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationClientAdmission)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
func (s *organizationService) SetOrganizationAdmission(ctx context.Context, in *v1.SetOrganizationAdmissionRequest) (*v1.OrganizationClientAdmission, error) {
	var result domain.OrganizationClientAdmission
	e := s.call(ctx, in.GetOrganizationId(), true, func(t ports.AppTx, a domain.Operator, o domain.Organization) error {
		b := in.GetBody()
		if b == nil || b.ConfigVersion == nil {
			return domain.ErrInvalid
		}
		var e error
		result, e = s.server.Service.Organizations().SetOrganizationAdmission(t, a, o, in.GetUserId(), in.GetClientId(), b.GetStatus(), b.GetConfigVersion(), b.GetReason())
		return e
	})
	if e != nil {
		return nil, e
	}
	out := new(v1.OrganizationClientAdmission)
	e = protojsoncompat.FromDTO(result, out)
	return out, e
}
