package domain

import "slices"

// Organization is a team directory, distinct from its dedicated App identity
// realm. Existing Apps are not implicitly organizations or organization members.
type Organization struct {
	ID, Slug, Name, IdentityAppID, Status string
	Version                               int64
}

// OrganizationMember binds a directory entry to one ordinary App User. Email
// addresses and platform Operator identities are never membership selectors.
type OrganizationMember struct {
	ID, OrganizationID, AppID, UserID, Role, Status string
	Version                                         int64
}

// OrganizationClientAdmission is an explicit member-to-RP admission. Its role
// is not a business permission and it does not grant Authova management access.
type OrganizationClientAdmission struct {
	ID, OrganizationID, MemberID, AppID, ClientID, Status string
	Version                                               int64
}

// OrganizationAdmission is an internal issuance decision, NOT a JWT or public
// claim contract. The future protocol adapter must not accept it from callers.
type OrganizationAdmission struct {
	OrganizationID, MemberID, ClientID, UserID           string
	OrganizationVersion, MemberVersion, AdmissionVersion int64
}

// AdmitOrganizationMember evaluates a consistent, authoritative primary-store
// snapshot for an authenticated User and the exact RP. It performs no lookup or
// authentication itself. Each code issue/exchange/refresh must acquire a fresh
// snapshot in its own transaction; caching this decision would bypass revocation.
// No protocol or management path uses this policy until persistence and those
// transaction integrations have been implemented and verified.
func AdmitOrganizationMember(o Organization, a App, u User, c Client, m OrganizationMember, g OrganizationClientAdmission) (OrganizationAdmission, error) {
	deny := func() (OrganizationAdmission, error) { return OrganizationAdmission{}, ErrForbidden }
	if o.ID == "" || o.IdentityAppID == "" || o.ID == o.IdentityAppID || o.Status != "active" || o.Version < 1 ||
		a.ID != o.IdentityAppID || a.Status != "active" || a.Issuer == "" {
		return deny()
	}
	if u.ID == "" || u.AppID != a.ID || u.Status != "active" ||
		c.ClientID == "" || c.AppID != a.ID || c.Status != "active" || c.System ||
		(c.Kind != "public" && c.Kind != "confidential") || !slices.Contains(c.Grants, "authorization_code") {
		return deny()
	}
	if m.ID == "" || m.OrganizationID != o.ID || m.AppID != a.ID || m.UserID != u.ID ||
		m.Status != "active" || m.Version < 1 {
		return deny()
	}
	switch m.Role {
	case "owner", "admin", "member":
	default:
		return deny()
	}
	if g.ID == "" || g.OrganizationID != o.ID || g.AppID != a.ID || g.MemberID != m.ID ||
		g.ClientID != c.ClientID || g.Status != "active" || g.Version < 1 {
		return deny()
	}
	return OrganizationAdmission{
		OrganizationID: o.ID, MemberID: m.ID, ClientID: c.ClientID, UserID: u.ID,
		OrganizationVersion: o.Version, MemberVersion: m.Version, AdmissionVersion: g.Version,
	}, nil
}
