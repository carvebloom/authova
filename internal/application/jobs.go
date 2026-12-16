package application

import (
	"encoding/json"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type JobCommand struct {
	Action   string `json:"action"`
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Reason   string `json:"reason"`
	Days     int    `json:"days"`
}
type Totals struct {
	Total    int `json:"total"`
	Disabled int `json:"disabled"`
	Risk     int `json:"risk"`
	MFA      int `json:"mfa"`
	Appeals  int `json:"appeals"`
}
type JobInfo struct {
	ID       string            `json:"id"`
	Revision int64             `json:"revision"`
	Kind     string            `json:"kind"`
	State    string            `json:"state"`
	Expires  int64             `json:"expires"`
	Maker    string            `json:"maker"`
	Platform bool              `json:"platform"`
	Command  *UserCommand      `json:"command,omitempty"`
	From     int64             `json:"from,omitempty"`
	To       int64             `json:"to,omitempty"`
	Rows     int               `json:"rows"`
	Days     map[string]Totals `json:"days,omitempty"`
}
type job struct {
	JobInfo
	LastID   string
	LastTime int64
}
type JobPage struct {
	CanExport bool      `json:"can_export"`
	Items     []JobInfo `json:"items"`
	Next      string    `json:"next_cursor"`
	Viewer    string    `json:"viewer"`
	Owner     bool      `json:"owner"`
}

func newJob(a domain.Operator, kind, state string, now time.Time) job {
	return job{JobInfo: JobInfo{ID: ID(), Kind: kind, State: state, Maker: a.ID, Platform: a.AppID == "", Expires: now.Add(24 * time.Hour).Unix()}}
}
func readJob(raw ports.Work) (job, error) {
	var w job
	if json.Unmarshal(raw.Payload, &w) != nil || w.ID != raw.ID || w.Revision != raw.Revision || w.State != raw.State || w.Kind != raw.Kind || w.Expires != raw.Expires || w.Kind == "review" && w.Command == nil {
		return job{}, domain.ErrUnavailable
	}
	return w, nil
}
func saveJob(t ports.AppTx, app, actor, action, reason string, w *job) error {
	w.Revision++
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	err = t.SaveWork(ports.Work{ID: w.ID, Kind: w.Kind, State: w.State, Expires: w.Expires, Revision: w.Revision - 1, Payload: data})
	if err != nil || action == "" {
		return err
	}
	return t.Audit(audit(app, actor, "work."+action, w.ID, reason))
}
func (s *Service) Jobs(t ports.AppTx, a domain.Operator, cursor string) (JobPage, error) {
	page := JobPage{Items: []JobInfo{}, Viewer: a.ID, Owner: a.Role == "owner"}
	if cursor != "" && !canonicalID(cursor) {
		return page, domain.ErrInvalid
	}
	if a.Role != "admin" && a.Role != "owner" {
		return page, domain.ErrForbidden
	}
	profile, e := s.effectiveProfile(t, a)
	if e != nil {
		return page, e
	}
	page.CanExport = profile == "default"
	rows, err := t.WorkList(cursor, s.Now().Unix())
	if err != nil {
		return page, err
	}
	for _, r := range rows[:min(len(rows), 20)] {
		w, e := readJob(r)
		if e != nil {
			return page, e
		}
		if page.Owner || w.Maker == a.ID && w.Platform == (a.AppID == "") && (page.CanExport || w.Kind == "review") {
			page.Items = append(page.Items, w.JobInfo)
		}
	}
	if len(rows) > 20 {
		page.Next = rows[19].ID
	}
	return page, nil
}

func (s *Service) ChangeJob(t ports.AppTx, a domain.Operator, app string, c JobCommand) (JobInfo, error) {
	var zero JobInfo
	if !ValidReason(c.Reason) {
		return zero, domain.ErrInvalid
	}
	if e := t.LockOwners(); e != nil {
		return zero, e
	}
	if e := s.allowed(t, a, "work"); e != nil {
		return zero, e
	}
	now := s.Now()
	if c.Action == "export" {
		if c.ID != "" || c.Revision != 0 || c.Days < 1 || c.Days > 90 {
			return zero, domain.ErrInvalid
		}
		n, e := t.ActiveReports()
		if e != nil {
			return zero, e
		}
		if n >= 4 {
			return zero, domain.ErrConflict
		}
		w := newJob(a, "export", "queued", now)
		w.From = DayStart(now).AddDate(0, 0, 1-c.Days).Unix()
		w.To = now.Unix() + 1
		w.LastTime = w.From
		err := saveJob(t, app, a.ID, c.Action, c.Reason, &w)
		return w.JobInfo, err
	}
	if !canonicalID(c.ID) {
		return zero, domain.ErrInvalid
	}
	raw, e := t.Work(c.ID, true)
	if e != nil {
		return zero, e
	}
	w, e := readJob(raw)
	if e != nil {
		return zero, e
	}
	if w.Revision != c.Revision || w.Expires <= now.Unix() {
		return zero, domain.ErrConflict
	}
	if a.Role != "owner" && (a.ID != w.Maker || w.Platform != (a.AppID == "")) {
		return zero, domain.ErrForbidden
	}
	switch c.Action {
	case "cancel":
		if w.State != "pending" && w.State != "queued" && w.State != "paused" {
			return zero, domain.ErrConflict
		}
		w.State = "canceled"
	case "approve", "reject":
		if w.Kind != "review" || w.State != "pending" {
			return zero, domain.ErrConflict
		}
		if a.Role != "owner" || w.Maker == a.ID {
			return zero, domain.ErrForbidden
		}
		w.State = "rejected"
		if c.Action == "approve" {
			if e = s.makerAllowed(t, app, w, w.Command.Action); e != nil {
				return zero, e
			}
			if e = s.applyUsers(t, a, app, *w.Command); e != nil {
				return zero, e
			}
			w.State = "approved"
		}
	case "pause", "resume":
		if w.Kind != "export" || c.Action == "pause" && w.State != "queued" || c.Action == "resume" && w.State != "paused" {
			return zero, domain.ErrConflict
		}
		w.State = "queued"
		if c.Action == "pause" {
			w.State = "paused"
		}
	default:
		return zero, domain.ErrInvalid
	}
	e = saveJob(t, app, a.ID, c.Action, c.Reason, &w)
	return w.JobInfo, e
}
