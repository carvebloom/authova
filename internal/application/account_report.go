package application

import (
	"errors"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type AccountReader interface {
	DeviceSessions(string, string, int) ([]domain.Session, error)
	ActiveForUser(string, int64, int64) (int, error)
	UserSignals(string, int64) (int64, int, error)
	OrganizationMember(string) (domain.OrganizationMember, error)
	MemberProjects(string, int) ([]ports.MemberProject, error)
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
	Organization string `json:"organization"`
	Role         string `json:"role"`
	Status       string `json:"status"`
}
type AccountDetail struct {
	AccountRow
	AppealText     string                `json:"appeal_text"`
	ActiveCount    int                   `json:"active_count"`
	Burst          bool                  `json:"burst"`
	ChangedDevice  bool                  `json:"changed_device"`
	ChangedNetwork bool                  `json:"changed_network"`
	Last           *time.Time            `json:"last,omitempty"`
	Failures       int                   `json:"failures"`
	Member         *Membership           `json:"member,omitempty"`
	Projects       []ports.MemberProject `json:"projects,omitempty"`
	MoreProjects   bool                  `json:"more_projects"`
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
	m, err := t.OrganizationMember(u.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Member = &Membership{Organization: m.OrganizationID, Status: m.Status, Role: m.Role}
	projects, err := t.MemberProjects(m.ID, 101)
	if err != nil {
		return out, err
	}
	out.MoreProjects = len(projects) > 100
	out.Projects = projects[:min(100, len(projects))]
	return out, nil
}
