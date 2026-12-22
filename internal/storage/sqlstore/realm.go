package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent/oauthclient"
	"github.com/carvebloom/authova/internal/ent/organization"
	"github.com/carvebloom/authova/internal/ent/organizationmember"
	"github.com/carvebloom/authova/internal/ports"
)

// A view shares the transaction and never changes its caller's scope. In
// particular, proving two clients in one request cannot leak the first scope.
func (t *tx) InOrganization(id string) ports.AppTx {
	view := *t
	view.org = id
	return &view
}

func (t *tx) ViewOrganization(id string) ports.OrganizationView {
	return t.InOrganization(id)
}

func (t *tx) RealmOrganizations() ([]domain.Organization, error) {
	rows, err := t.entities().Organization.Query().Where(organization.AppIDEQ(t.app)).Order(organization.ByID()).Limit(ports.MaxRealmOrganizations + 1).All(t.ctx)
	if err != nil {
		return nil, classify(err)
	}
	if len(rows) > ports.MaxRealmOrganizations {
		return nil, domain.ErrUnavailable
	}
	out := make([]domain.Organization, len(rows))
	for i, r := range rows {
		out[i] = organizationDomain(r)
	}
	return out, nil
}

// An empty ID is an unassigned client. It must never select a sibling by
// directory order, even if the realm currently has only one organization.
func (t *tx) ClientOrganization(client string) (string, error) {
	row, err := t.entities().OAuthClient.Query().Where(oauthclient.AppIDEQ(t.app), oauthclient.ClientIDEQ(client)).Select(oauthclient.FieldOrganizationID).Only(t.ctx)
	if err != nil {
		return "", classify(err)
	}
	return row.OrganizationID, nil
}

func (t *tx) UserMemberships(user string) ([]domain.OrganizationMember, error) {
	rows, err := t.entities().OrganizationMember.Query().Where(organizationmember.AppIDEQ(t.app), organizationmember.UserIDEQ(user)).Order(organizationmember.ByOrganizationID()).Limit(ports.MaxRealmOrganizations + 1).All(t.ctx)
	if err != nil {
		return nil, classify(err)
	}
	if len(rows) > ports.MaxRealmOrganizations {
		return nil, domain.ErrUnavailable
	}
	out := make([]domain.OrganizationMember, len(rows))
	for i, r := range rows {
		out[i] = memberDomain(r)
	}
	return out, nil
}

func (t *tx) bindClientOrganization(client, org string) error {
	if !t.write || org == "" {
		return domain.ErrForbidden
	}
	current, err := t.ClientOrganization(client)
	if err != nil {
		return err
	}
	if current == org {
		return nil
	}
	if current != "" {
		return domain.ErrConflict
	}
	n, err := t.entities().OAuthClient.Update().Where(oauthclient.AppIDEQ(t.app), oauthclient.ClientIDEQ(client), oauthclient.OrganizationIDIsNil()).SetOrganizationID(org).Save(t.ctx)
	return organizationCAS(n, err)
}

func (t *tx) selectedOrganization() (string, error) {
	if t.org != "" {
		return t.org, nil
	}
	org, err := t.Organization()
	return org.ID, err
}

func (t *tx) HasOrganizations() (bool, error) {
	exists, err := t.entities().Organization.Query().Where(organization.AppIDEQ(t.app)).Exist(t.ctx)
	return exists, classify(err)
}
