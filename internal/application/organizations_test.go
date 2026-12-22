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

func (t *organizationPolicyTx) ViewOrganization(string) ports.OrganizationView { return t }
func (t *organizationPolicyTx) HasOrganizations() (bool, error) {
	if errors.Is(t.orgErr, domain.ErrNotFound) {
		return false, nil
	}
	return true, t.orgErr
}
func (t *organizationPolicyTx) UserMemberships(string) ([]domain.OrganizationMember, error) {
	return []domain.OrganizationMember{t.member}, t.memberErr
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
	return organizationPolicyTx{org: domain.Organization{ID: "org", IdentityAppID: "app", Status: "active", Version: 2}, app: domain.App{ID: "app", Issuer: "https://example.test/a/app", Status: "active"}, user: domain.User{ID: "user", AppID: "app", Status: "active"}, client: domain.Client{OrganizationID: "org", ClientID: "client", AppID: "app", Kind: "confidential", Grants: []string{"authorization_code"}, Status: "active"}, member: domain.OrganizationMember{ID: "member", OrganizationID: "org", AppID: "app", UserID: "user", Role: "owner", Status: "active", Version: 1}, grant: domain.OrganizationClientAdmission{ID: "grant", OrganizationID: "org", AppID: "app", MemberID: "member", ClientID: "client", Status: "active", Version: 1}, agentErr: domain.ErrNotFound, owners: 1}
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
		{"unbound-client", func(x *organizationPolicyTx) { x.client.OrganizationID = "" }, domain.ErrForbidden, false},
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

func (t *organizationPolicyTx) PutOrganizationAdmission(domain.OrganizationClientAdmission, int64) error {
	t.writes++
	return nil
}

func TestAdmissionTransitionGuards(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*organizationPolicyTx)
	}{
		{"organization", func(x *organizationPolicyTx) { x.org.Status = "disabled" }},
		{"membership", func(x *organizationPolicyTx) { x.member.Status = "disabled" }},
		{"client", func(x *organizationPolicyTx) { x.client.Status = "disabled" }},
		{"user", func(x *organizationPolicyTx) { x.user.Status = "disabled" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := organizationPolicyFixture()
			tc.change(&x)
			s := (&Service{}).Organizations()
			set := func(status string) error {
				_, err := s.setAdmission(&x, "actor", x.org, x.user.ID, x.client.ClientID, status, 1, "test decision")
				return err
			}
			if !errors.Is(set("active"), domain.ErrConflict) || x.writes != 0 {
				t.Fatal("inactive grant accepted")
			}
			if err := set("revoked"); err != nil || x.writes != 1 {
				t.Fatal("withdrawal blocked", err)
			}
		})
	}
}
