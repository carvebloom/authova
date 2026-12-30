package ports

import "github.com/carvebloom/authova/internal/domain"

const MaxRealmOrganizations = 64

// OrganizationView scopes policy reads to one directory in the current transaction.
type OrganizationView interface {
	Organization() (domain.Organization, error)
	OrganizationMember(string) (domain.OrganizationMember, error)
	OrganizationAdmission(string, string) (domain.OrganizationClientAdmission, error)
	OrganizationOwnerCount() (int, error)
}

// OrganizationTx is App-scoped. The store locks the organization row before any
// App write callback, so credential issuance and directory revocation serialize.
type OrganizationTx interface {
	InOrganization(string) AppTx
	ViewOrganization(string) OrganizationView
	HasOrganizations() (bool, error)
	RealmOrganizations() ([]domain.Organization, error)
	UserMemberships(string) ([]domain.OrganizationMember, error)
	UserProjects(userID, after string, limit int) ([]MemberProject, error)
	BindOrganizationToken(string, domain.OrganizationAdmission) error
	Organization() (domain.Organization, error)
	UpdateOrganization(domain.Organization) error
	OrganizationMember(string) (domain.OrganizationMember, error)
	ProjectAdmissions(string, []domain.OrganizationMember) ([]domain.OrganizationClientAdmission, error)
	OrganizationMembers(string, int) ([]domain.OrganizationMember, error)
	PutOrganizationMember(domain.OrganizationMember, int64) error
	OrganizationAdmission(string, string) (domain.OrganizationClientAdmission, error)
	PutOrganizationAdmission(domain.OrganizationClientAdmission, int64) error
	OrganizationOwnerCount() (int, error)
}

// OrganizationPlatformTx contains directory metadata only, never scoped users.
type OrganizationPlatformTx interface {
	RealmSize(string) (int, error)
	Organization(string, bool) (domain.Organization, error)
	Organizations(string, int, string, bool) ([]domain.Organization, error)
	CreateOrganization(domain.Organization) error
}

type MemberProject struct {
	ClientStatus string `json:"client_status"`
	Organization string `json:"organization"`
	Name         string `json:"name"`
	ID           string `json:"id"`
	Status       string `json:"status"`
}
