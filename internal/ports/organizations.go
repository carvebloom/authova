package ports

import "github.com/carvebloom/authova/internal/domain"

// OrganizationTx is App-scoped. The store locks the organization row before any
// App write callback, so credential issuance and directory revocation serialize.
type OrganizationTx interface {
	MemberProjects(member string, limit int) ([]MemberProject, error)
	BindOrganizationToken(string, domain.OrganizationAdmission) error
	Organization() (domain.Organization, error)
	UpdateOrganization(domain.Organization) error
	OrganizationMember(string) (domain.OrganizationMember, error)
	OrganizationMembers(string, int) ([]domain.OrganizationMember, error)
	PutOrganizationMember(domain.OrganizationMember, int64) error
	OrganizationAdmission(string, string) (domain.OrganizationClientAdmission, error)
	PutOrganizationAdmission(domain.OrganizationClientAdmission, int64) error
	OrganizationOwnerCount() (int, error)
}

// OrganizationPlatformTx contains directory metadata only, never scoped users.
type OrganizationPlatformTx interface {
	Organization(string, bool) (domain.Organization, error)
	Organizations(string, int) ([]domain.Organization, error)
	CreateOrganization(domain.Organization) error
}

type MemberProject struct {
	Name   string `json:"name"`
	ID     string `json:"id"`
	Status string `json:"status"`
}
