package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/organization"
	"github.com/carvebloom/authova/internal/ent/organizationclientadmission"
	"github.com/carvebloom/authova/internal/ent/organizationmember"
	"github.com/carvebloom/authova/internal/ent/user"
	"github.com/carvebloom/authova/internal/ports"
)

func organizationDomain(r *ent.Organization) domain.Organization {
	return domain.Organization{ID: r.ID, IdentityAppID: r.AppID, Slug: r.Slug, Name: r.Name, Status: r.Status, Version: r.ConfigVersion}
}
func memberDomain(r *ent.OrganizationMember) domain.OrganizationMember {
	return domain.OrganizationMember{ID: r.ID, OrganizationID: r.OrganizationID, AppID: r.AppID, UserID: r.UserID, Role: r.Role, Status: r.Status, Version: r.ConfigVersion}
}
func admissionDomain(r *ent.OrganizationClientAdmission) domain.OrganizationClientAdmission {
	return domain.OrganizationClientAdmission{ID: r.ID, OrganizationID: r.OrganizationID, AppID: r.AppID, MemberID: r.MemberID, ClientID: r.ClientID, Status: r.Status, Version: r.ConfigVersion}
}
func (t *tx) lockOrganization() error {
	if !t.write || t.app == "" {
		return domain.ErrForbidden
	}
	_, e := t.entities().Organization.Query().Where(organization.AppIDEQ(t.app)).ForUpdate().Only(t.ctx)
	if ent.IsNotFound(e) {
		return nil
	}
	return classify(e)
}
func (p *platformTx) Organization(id string, lock bool) (domain.Organization, error) {
	q := p.entities().Organization.Query().Where(organization.IDEQ(id))
	if lock {
		if !p.write {
			return domain.Organization{}, domain.ErrForbidden
		}
		q.ForUpdate()
	}
	r, e := q.Only(p.ctx)
	if e != nil {
		return domain.Organization{}, classify(e)
	}
	return organizationDomain(r), nil
}
func (p *platformTx) Organizations(after string, n int) ([]domain.Organization, error) {
	rows, e := p.entities().Organization.Query().Where(organization.IDGT(after)).Order(ent.Asc(organization.FieldID)).Limit(n).All(p.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.Organization, 0, len(rows))
	for _, r := range rows {
		out = append(out, organizationDomain(r))
	}
	return out, nil
}
func (p *platformTx) CreateOrganization(o domain.Organization) error {
	if !p.write || p.app != "" || o.ID == "" || o.IdentityAppID == "" || o.ID == o.IdentityAppID || o.Status != "pending_bootstrap" || o.Version != 1 {
		return domain.ErrForbidden
	}
	_, e := p.entities().Organization.Create().SetID(o.ID).SetAppID(o.IdentityAppID).SetSlug(o.Slug).SetName(o.Name).SetStatus(o.Status).SetConfigVersion(o.Version).Save(p.ctx)
	return classify(e)
}
func (t *tx) Organization() (domain.Organization, error) {
	r, e := t.entities().Organization.Query().Where(organization.AppIDEQ(t.app)).Only(t.ctx)
	if e != nil {
		return domain.Organization{}, classify(e)
	}
	return organizationDomain(r), nil
}
func (t *tx) UpdateOrganization(o domain.Organization) error {
	if !t.write || o.IdentityAppID != t.app || o.Version < 2 {
		return domain.ErrForbidden
	}
	n, e := t.entities().Organization.Update().Where(organization.AppIDEQ(t.app), organization.IDEQ(o.ID), organization.ConfigVersionEQ(o.Version-1), organization.SlugEQ(o.Slug)).SetName(o.Name).SetStatus(o.Status).SetConfigVersion(o.Version).Save(t.ctx)
	return organizationCAS(n, e)
}
func (t *tx) OrganizationMember(id string) (domain.OrganizationMember, error) {
	r, e := t.entities().OrganizationMember.Query().Where(organizationmember.AppIDEQ(t.app), organizationmember.UserIDEQ(id)).Only(t.ctx)
	if e != nil {
		return domain.OrganizationMember{}, classify(e)
	}
	return memberDomain(r), nil
}
func (t *tx) OrganizationMembers(after string, n int) ([]domain.OrganizationMember, error) {
	rows, e := t.entities().OrganizationMember.Query().Where(organizationmember.AppIDEQ(t.app), organizationmember.IDGT(after)).Order(ent.Asc(organizationmember.FieldID)).Limit(n).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.OrganizationMember, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	// Resolve only this page and realm in a single query. Never expose the user payload.
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.UserID)
	}
	profiles, e := t.entities().User.Query().Where(user.AppIDEQ(t.app), user.IDIn(ids...)).Select(user.FieldID, user.FieldPayload).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	names := make(map[string]string, len(profiles))
	for _, row := range profiles {
		var u domain.User
		if e = t.open("user", row.Payload, &u); e != nil {
			return nil, e
		}
		if u.ID != row.ID || u.AppID != t.app {
			return nil, domain.ErrForbidden
		}
		names[row.ID] = u.DisplayName
	}
	for _, r := range rows {
		m := memberDomain(r)
		m.DisplayName = names[r.UserID]
		out = append(out, m)
	}
	return out, nil
}
func (t *tx) PutOrganizationMember(m domain.OrganizationMember, expected int64) error {
	if !t.write || m.AppID != t.app || expected < 0 || m.Version != expected+1 {
		return domain.ErrForbidden
	}
	o, e := t.Organization()
	if e != nil {
		return e
	}
	if o.ID != m.OrganizationID {
		return domain.ErrForbidden
	}
	if _, e = t.User(m.UserID, false); e != nil {
		return e
	}
	if expected == 0 {
		_, e = t.entities().OrganizationMember.Create().SetID(m.ID).SetAppID(t.app).SetOrganizationID(m.OrganizationID).SetUserID(m.UserID).SetRole(m.Role).SetStatus(m.Status).SetConfigVersion(m.Version).Save(t.ctx)
		return classify(e)
	}
	n, e := t.entities().OrganizationMember.Update().Where(organizationmember.AppIDEQ(t.app), organizationmember.IDEQ(m.ID), organizationmember.OrganizationIDEQ(o.ID), organizationmember.UserIDEQ(m.UserID), organizationmember.ConfigVersionEQ(expected)).SetRole(m.Role).SetStatus(m.Status).SetConfigVersion(m.Version).Save(t.ctx)
	return organizationCAS(n, e)
}
func (t *tx) OrganizationAdmission(member, client string) (domain.OrganizationClientAdmission, error) {
	r, e := t.entities().OrganizationClientAdmission.Query().Where(organizationclientadmission.AppIDEQ(t.app), organizationclientadmission.MemberIDEQ(member), organizationclientadmission.ClientIDEQ(client)).Only(t.ctx)
	if e != nil {
		return domain.OrganizationClientAdmission{}, classify(e)
	}
	return admissionDomain(r), nil
}
func (t *tx) PutOrganizationAdmission(g domain.OrganizationClientAdmission, expected int64) error {
	if !t.write || g.AppID != t.app || expected < 0 || g.Version != expected+1 {
		return domain.ErrForbidden
	}
	o, e := t.Organization()
	if e != nil {
		return e
	}
	if o.ID != g.OrganizationID {
		return domain.ErrForbidden
	}
	if expected == 0 {
		_, e = t.entities().OrganizationClientAdmission.Create().SetID(g.ID).SetAppID(t.app).SetOrganizationID(g.OrganizationID).SetMemberID(g.MemberID).SetClientID(g.ClientID).SetStatus(g.Status).SetConfigVersion(g.Version).Save(t.ctx)
		return classify(e)
	}
	n, e := t.entities().OrganizationClientAdmission.Update().Where(organizationclientadmission.AppIDEQ(t.app), organizationclientadmission.IDEQ(g.ID), organizationclientadmission.OrganizationIDEQ(o.ID), organizationclientadmission.MemberIDEQ(g.MemberID), organizationclientadmission.ClientIDEQ(g.ClientID), organizationclientadmission.ConfigVersionEQ(expected)).SetStatus(g.Status).SetConfigVersion(g.Version).Save(t.ctx)
	return organizationCAS(n, e)
}
func (t *tx) OrganizationOwnerCount() (int, error) {
	var count int
	e := t.sql.QueryRowContext(t.ctx, "SELECT count(*) FROM organization_members m JOIN users u ON u.app_id=m.app_id AND u.id=m.user_id WHERE m.app_id=? AND m.role='owner' AND m.status='active' AND u.status='active'", t.app).Scan(&count)
	return count, classify(e)
}
func organizationCAS(n int, e error) error {
	if e != nil {
		return classify(e)
	}
	if n != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (t *tx) BindOrganizationToken(id string, p domain.OrganizationAdmission) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, e := t.entities().OrganizationToken.Create().SetID(id).SetAppID(t.app).SetOrganizationID(p.OrganizationID).SetMemberID(p.MemberID).SetAdmissionID(p.AdmissionID).SetOrganizationVersion(p.OrganizationVersion).SetMemberVersion(p.MemberVersion).SetAdmissionVersion(p.AdmissionVersion).Save(t.ctx)
	return classify(e)
}

// Drive the join from the member index. Pagination must apply to assigned
// projects, not the first N clients in the entire application.
func (t *tx) MemberProjects(member string, limit int) ([]ports.MemberProject, error) {
	if member == "" || limit < 1 || limit > 101 {
		return nil, domain.ErrInvalid
	}
	rows, err := t.rows("SELECT g.client_id,g.status,c.payload FROM organization_client_admissions g JOIN clients c ON c.app_id=g.app_id AND c.client_id=g.client_id WHERE g.app_id=? AND g.member_id=? ORDER BY g.client_id LIMIT ?", t.app, member, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.MemberProject{}
	for rows.Next() {
		var r ports.MemberProject
		var payload []byte
		if err = rows.Scan(&r.ID, &r.Status, &payload); err != nil {
			return nil, classify(err)
		}
		var c domain.Client
		if err = t.open("client", payload, &c); err != nil {
			return nil, err
		}
		if c.AppID != t.app || c.ClientID != r.ID {
			return nil, domain.ErrUnavailable
		}
		if !c.System {
			r.Name = c.Name
			out = append(out, r)
		}
	}
	return out, classify(rows.Err())
}
