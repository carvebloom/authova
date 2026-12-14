package domain

import "slices"

// Organization is a team directory, distinct from its dedicated App identity
// realm. Existing Apps are not implicitly organizations or organization members.
type Organization struct {
	ID            string `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	IdentityAppID string `json:"identity_app_id"`
	Status        string `json:"status"`
	Version       int64  `json:"config_version"`
}

// OrganizationMember never links identities by email or platform Operator ID.
type OrganizationMember struct {
	DisplayName    string `json:"display_name,omitempty"` // List presentation only. Never used for membership or admission.
	ID             string `json:"id"`
	OrganizationID string `json:"organization_id"`
	AppID          string `json:"app_id"`
	UserID         string `json:"user_id"`
	Role           string `json:"role"`
	Status         string `json:"status"`
	Version        int64  `json:"config_version"`
}

// OrganizationClientAdmission is RP admission, not business authorization.
type OrganizationClientAdmission struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organization_id"`
	AppID          string `json:"app_id"`
	MemberID       string `json:"member_id"`
	ClientID       string `json:"client_id"`
	Status         string `json:"status"`
	Version        int64  `json:"config_version"`
}

// OrganizationAdmission is an internal issuance decision, NOT a JWT or public
// claim contract. The future protocol adapter must not accept it from callers.
type OrganizationAdmission struct {
	OrganizationID, MemberID, ClientID, UserID, AdmissionID string
	OrganizationVersion, MemberVersion, AdmissionVersion    int64
}

// AdmitOrganizationMember evaluates a consistent, authoritative primary-store
// snapshot for an authenticated User and the exact RP. It performs no lookup or
// authentication itself. Each code issue/exchange/refresh must acquire a fresh
// snapshot in its own transaction; caching this decision would bypass revocation.
// Protocol callers must obtain the snapshot under the store organization lock;
// this pure predicate does not itself authenticate a caller or acquire that lock.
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
		OrganizationID: o.ID, MemberID: m.ID, ClientID: c.ClientID, UserID: u.ID, AdmissionID: g.ID,
		OrganizationVersion: o.Version, MemberVersion: m.Version, AdmissionVersion: g.Version,
	}, nil
}
