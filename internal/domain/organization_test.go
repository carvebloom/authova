package domain

import (
	"errors"
	"testing"
)

func TestOrganizationAdmissionRequiresExactDirectoryAndRP(t *testing.T) {
	o := Organization{ID: "org", IdentityAppID: "realm", Status: "active", Version: 2}
	a := App{ID: "realm", Issuer: "https://id.example.test/a/realm", Status: "active"}
	u := User{ID: "person", AppID: a.ID, Status: "active", Email: "same@example.test"}
	c := Client{ClientID: "rp-a", AppID: a.ID, Status: "active", Kind: "confidential", Grants: []string{"authorization_code"}}
	m := OrganizationMember{ID: "membership", OrganizationID: o.ID, AppID: a.ID, UserID: u.ID, Role: "member", Status: "active", Version: 3}
	g := OrganizationClientAdmission{ID: "admission", OrganizationID: o.ID, AppID: a.ID, MemberID: m.ID, ClientID: c.ClientID, Status: "active", Version: 4}
	for _, role := range []string{"owner", "admin", "member"} {
		member := m
		member.Role = role
		got, err := AdmitOrganizationMember(o, a, u, c, member, g)
		want := OrganizationAdmission{OrganizationID: o.ID, MemberID: m.ID, ClientID: c.ClientID, UserID: u.ID, AdmissionID: g.ID, OrganizationVersion: 2, MemberVersion: 3, AdmissionVersion: 4}
		if err != nil || got != want {
			t.Fatalf("directory role %s did not produce exact identity/version binding: %v", role, err)
		}
	}
	type snapshot struct {
		o Organization
		a App
		u User
		c Client
		m OrganizationMember
		g OrganizationClientAdmission
	}
	cases := []struct {
		name   string
		mutate func(*snapshot)
	}{
		{"missing-organization", func(s *snapshot) { s.o = Organization{} }},
		{"unbootstrapped-organization", func(s *snapshot) { s.o.Status = "pending_bootstrap" }},
		{"disabled-organization", func(s *snapshot) { s.o.Status = "disabled" }},
		{"app-not-an-organization", func(s *snapshot) { s.o.ID = s.a.ID }},
		{"machine-only-client", func(s *snapshot) { s.c.Grants = []string{"client_credentials"} }},
		{"unknown-client-kind", func(s *snapshot) { s.c.Kind = "operator" }},
		{"wrong-realm", func(s *snapshot) { s.o.IdentityAppID = "other-realm" }},
		{"disabled-app", func(s *snapshot) { s.a.Status = "disabled" }},
		{"missing-issuer", func(s *snapshot) { s.a.Issuer = "" }},
		{"same-email-other-subject", func(s *snapshot) { s.u.ID = "other-person" }},
		{"cross-app-user", func(s *snapshot) { s.u.AppID = "other-realm" }},
		{"disabled-user", func(s *snapshot) { s.u.Status = "disabled" }},
		{"system-management-client", func(s *snapshot) { s.c.System = true }},
		{"disabled-client", func(s *snapshot) { s.c.Status = "disabled" }},
		{"cross-app-client", func(s *snapshot) { s.c.AppID = "other-realm" }},
		{"app-owner-without-membership", func(s *snapshot) { s.u.AdminRole = "owner"; s.m = OrganizationMember{} }},
		{"other-organization-member", func(s *snapshot) { s.m.OrganizationID = "other-org" }},
		{"cross-app-member", func(s *snapshot) { s.m.AppID = "other-realm" }},
		{"disabled-member", func(s *snapshot) { s.m.Status = "disabled" }},
		{"unknown-directory-role", func(s *snapshot) { s.m.Role = "operator" }},
		{"owner-without-rp-admission", func(s *snapshot) { s.m.Role = "owner"; s.g = OrganizationClientAdmission{} }},
		{"other-member-admission", func(s *snapshot) { s.g.MemberID = "other-member" }},
		{"other-organization-admission", func(s *snapshot) { s.g.OrganizationID = "other-org" }},
		{"cross-app-admission", func(s *snapshot) { s.g.AppID = "other-realm" }},
		{"different-rp", func(s *snapshot) { s.c.ClientID = "rp-b" }},
		{"revoked-admission", func(s *snapshot) { s.g.Status = "revoked" }},
		{"missing-org-version", func(s *snapshot) { s.o.Version = 0 }},
		{"missing-member-version", func(s *snapshot) { s.m.Version = 0 }},
		{"missing-admission-version", func(s *snapshot) { s.g.Version = 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := snapshot{o, a, u, c, m, g}
			tc.mutate(&s)
			decision, err := AdmitOrganizationMember(s.o, s.a, s.u, s.c, s.m, s.g)
			if !errors.Is(err, ErrForbidden) || decision != (OrganizationAdmission{}) {
				t.Fatal("invalid binding authorized or returned a partial identity", err)
			}
		})
	}
}
