package application

import (
	"regexp"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type AccountReader interface {
	DeviceSessions(string, string, int) ([]domain.Session, error)
	ActiveForUser(string, int64, int64) (int, error)
	UserSignals(string, int64) (int64, int, error)
}

type AccountRow struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Epoch    int64     `json:"epoch"`
	Revision int64     `json:"revision"`
	Created  time.Time `json:"created"`
	Status   string    `json:"status"`
	Until    int64     `json:"until"`
	Flag     bool      `json:"flag"`
	Appeal   bool      `json:"appeal"`
	Reset    bool      `json:"reset"`
	MFA      bool      `json:"mfa"`
	Password bool      `json:"password"`
}

type AccountPage struct {
	Items []AccountRow `json:"items"`
	Next  string       `json:"next"`
}
type Membership struct {
	Name               string `json:"name"`
	OrganizationStatus string `json:"organization_status"`
	Organization       string `json:"organization"`
	Role               string `json:"role"`
	Status             string `json:"status"`
}
type AccountDetail struct {
	AccountRow
	AppealText     string     `json:"appeal_text"`
	ActiveCount    int        `json:"active_count"`
	Burst          bool       `json:"burst"`
	ChangedDevice  bool       `json:"changed_device"`
	ChangedNetwork bool       `json:"changed_network"`
	Last           *time.Time `json:"last,omitempty"`
	Failures       int        `json:"failures"`
}

func AccountSummary(u domain.User) AccountRow {
	return AccountRow{ID: u.ID, Name: u.DisplayName, Epoch: u.Epoch, Revision: u.ReviewVersion, Created: u.CreatedAt, Status: u.Status, Until: u.BanUntil, Flag: u.Risk, Appeal: u.Appeal != "", Reset: u.ResetRequired, MFA: u.TOTPSecret != "", Password: u.PasswordHash != ""}
}

// Only the two latest sessions and the time of the third are needed here.
// Device history is independently paged by the devices endpoint.
func UserRecord(t AccountReader, u domain.User, now time.Time) (AccountDetail, error) {
	out := AccountDetail{AccountRow: AccountSummary(u), AppealText: u.Appeal}
	sessions, err := t.DeviceSessions(u.ID, "", 3)
	if err != nil {
		return out, err
	}
	if u.Status == "active" {
		out.ActiveCount, err = t.ActiveForUser(u.ID, u.Epoch, now.Unix())
		if err != nil {
			return out, err
		}
	}
	if len(sessions) > 1 {
		a, b := sessions[0], sessions[1]
		out.ChangedDevice = a.Device != "" && b.Device != "" && a.Device != b.Device
		out.ChangedNetwork = a.Network != "" && b.Network != "" && a.Network != b.Network
	}
	out.Burst = len(sessions) == 3 && !sessions[2].CreatedAt.Before(now.Add(-10*time.Minute))
	today := DayStart(now)
	last, failures, err := t.UserSignals(u.ID, today.Unix())
	if err != nil {
		return out, err
	}
	if last > 0 && last >= today.AddDate(0, 0, -89).Unix() {
		v := time.Unix(last, 0).UTC()
		out.Last = &v
	}
	out.Failures = failures
	return out, nil
}

type ProjectReader interface {
	UserMemberships(string) ([]domain.OrganizationMember, error)
	RealmOrganizations() ([]domain.Organization, error)
	UserProjects(string, string, int) ([]ports.MemberProject, error)
}

type ProjectPage struct {
	User        string                `json:"user"`
	Memberships []Membership          `json:"memberships"`
	Items       []ports.MemberProject `json:"items"`
	Next        string                `json:"next"`
}

var projectCursor = regexp.MustCompile(`^avc_[0-9a-f]{26}$`)

// Each client is bound to one organization. Its immutable ID is a unique
// cursor even when the user belongs to several directories in the same realm.
func UserProjectPage(t ProjectReader, user, after string, limit int) (ProjectPage, error) {
	out := ProjectPage{User: user, Memberships: []Membership{}, Items: []ports.MemberProject{}}
	if !canonicalID(user) || limit < 1 || limit > 100 || after != "" && !projectCursor.MatchString(after) {
		return out, domain.ErrInvalid
	}
	members, err := t.UserMemberships(user)
	if err != nil || len(members) == 0 {
		return out, err
	}
	orgs, err := t.RealmOrganizations()
	if err != nil {
		return out, err
	}
	byID := make(map[string]domain.Organization, len(orgs))
	for _, o := range orgs {
		byID[o.ID] = o
	}
	for _, m := range members {
		o, ok := byID[m.OrganizationID]
		if !ok || m.UserID != user || m.AppID != o.IdentityAppID {
			return out, domain.ErrUnavailable
		}
		out.Memberships = append(out.Memberships, Membership{Organization: o.ID, Name: o.Name, OrganizationStatus: o.Status, Role: m.Role, Status: m.Status})
	}
	projects, err := t.UserProjects(user, after, limit+1)
	if err != nil {
		return out, err
	}
	if len(projects) > limit {
		out.Next = projects[limit-1].ID
		projects = projects[:limit]
	}
	out.Items = projects
	return out, nil
}
