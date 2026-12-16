package application

import (
	"errors"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"testing"
)

type organizationPolicyTx struct {
	ports.AppTx
	org                                   domain.Organization
	app                                   domain.App
	user                                  domain.User
	client                                domain.Client
	member                                domain.OrganizationMember
	grant                                 domain.OrganizationClientAdmission
	orgErr, memberErr, grantErr, agentErr error
	owners, writes                        int
}

func (t *organizationPolicyTx) Organization() (domain.Organization, error) { return t.org, t.orgErr }
func (t *organizationPolicyTx) App() (domain.App, error)                   { return t.app, nil }
func (t *organizationPolicyTx) User(string, bool) (domain.User, error)     { return t.user, nil }
func (t *organizationPolicyTx) Client(string) (domain.Client, error)       { return t.client, nil }
func (t *organizationPolicyTx) OrganizationMember(string) (domain.OrganizationMember, error) {
	return t.member, t.memberErr
}
func (t *organizationPolicyTx) OrganizationAdmission(string, string) (domain.OrganizationClientAdmission, error) {
	return t.grant, t.grantErr
}
func (t *organizationPolicyTx) AgentByClient(string) (domain.Agent, error) {
	return domain.Agent{}, t.agentErr
}
func (t *organizationPolicyTx) OrganizationOwnerCount() (int, error) { return t.owners, nil }
func (t *organizationPolicyTx) PutOrganizationMember(domain.OrganizationMember, int64) error {
	t.writes++
	return nil
}
func (t *organizationPolicyTx) UpdateOrganization(domain.Organization) error { t.writes++; return nil }
func (t *organizationPolicyTx) Audit(domain.Audit) error                     { return nil }
func organizationPolicyFixture() organizationPolicyTx {
	return organizationPolicyTx{org: domain.Organization{ID: "org", IdentityAppID: "app", Status: "active", Version: 2}, app: domain.App{ID: "app", Issuer: "https://example.test/a/app", Status: "active"}, user: domain.User{ID: "user", AppID: "app", Status: "active"}, client: domain.Client{ClientID: "client", AppID: "app", Kind: "confidential", Grants: []string{"authorization_code"}, Status: "active"}, member: domain.OrganizationMember{ID: "member", OrganizationID: "org", AppID: "app", UserID: "user", Role: "owner", Status: "active", Version: 1}, grant: domain.OrganizationClientAdmission{ID: "grant", OrganizationID: "org", AppID: "app", MemberID: "member", ClientID: "client", Status: "active", Version: 1}, agentErr: domain.ErrNotFound, owners: 1}
}
func TestOrganizationProofDoesNotConvertDependencyFailureToLegacyAllow(t *testing.T) {
	cases := []struct {
		name   string
		change func(*organizationPolicyTx)
		want   error
		proof  bool
	}{
		{"unbound-legacy-app", func(x *organizationPolicyTx) { x.orgErr = domain.ErrNotFound }, nil, false},
		{"organization-storage-unavailable", func(x *organizationPolicyTx) { x.orgErr = domain.ErrUnavailable }, domain.ErrUnavailable, false},
		{"member-missing", func(x *organizationPolicyTx) { x.memberErr = domain.ErrNotFound }, domain.ErrForbidden, false},
		{"admission-missing", func(x *organizationPolicyTx) { x.grantErr = domain.ErrNotFound }, domain.ErrForbidden, false},
		{"member-storage-unavailable", func(x *organizationPolicyTx) { x.memberErr = domain.ErrUnavailable }, domain.ErrUnavailable, false},
		{"agent-storage-unavailable", func(x *organizationPolicyTx) { x.agentErr = domain.ErrUnavailable }, domain.ErrUnavailable, false},
		{"agent-is-not-a-team-rp", func(x *organizationPolicyTx) { x.agentErr = nil }, domain.ErrForbidden, false},
		{"exact-member-admitted", func(x *organizationPolicyTx) {}, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := organizationPolicyFixture()
			c.change(&x)
			proof, e := OrganizationProof(&x, x.user.ID, x.client.ClientID)
			if !errors.Is(e, c.want) || (proof != nil) != c.proof {
				t.Fatal("unexpected org proof decision", e)
			}
			if proof != nil && (proof.UserID != x.user.ID || proof.AdmissionID != x.grant.ID) {
				t.Fatal("proof identity lost")
			}
		})
	}
}
func TestOrganizationLastOwnerAndCASFailBeforeWrite(t *testing.T) {
	s := new(Service)
	x := organizationPolicyFixture()
	if _, e := s.Organizations().SetOrganizationMember(&x, domain.Operator{}, x.org, x.user.ID, "member", "active", 1, "explicit demotion"); !errors.Is(e, domain.ErrConflict) {
		t.Fatal("last owner removed", e)
	}
	if _, e := s.Organizations().SetOrganizationMember(&x, domain.Operator{}, x.org, x.user.ID, "owner", "disabled", 1, "explicit disable"); !errors.Is(e, domain.ErrConflict) {
		t.Fatal("last owner disabled", e)
	}
	if _, e := s.Organizations().SetOrganizationMember(&x, domain.Operator{}, x.org, x.user.ID, "owner", "active", 0, "stale mutation"); !errors.Is(e, domain.ErrConflict) {
		t.Fatal("stale member revision accepted", e)
	}
	if e := ProtectOrganizationOwner(&x, x.user.ID); !errors.Is(e, domain.ErrConflict) {
		t.Fatal("last owner user could be disabled/erased", e)
	}
	x.org.Status = "pending_bootstrap"
	x.owners = 0
	if _, e := s.Organizations().ChangeOrganization(&x, domain.Operator{}, x.org, "active", x.org.Version, "activate without owner"); !errors.Is(e, domain.ErrConflict) {
		t.Fatal("empty organization activated", e)
	}
	if x.writes != 0 {
		t.Fatal("rejected mutation reached persistence")
	}
}
