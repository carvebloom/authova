package application

import (
	"encoding/json"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type JobCommand struct {
	Action   domain.WorkAction `json:"action"`
	ID       string            `json:"id"`
	Revision int64             `json:"revision"`
	Reason   string            `json:"reason"`
	Days     int               `json:"days"`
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
	Kind     domain.WorkKind   `json:"kind"`
	State    domain.WorkState  `json:"state"`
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

func newJob(a domain.Operator, kind domain.WorkKind, state domain.WorkState, now time.Time) job {
	return job{JobInfo: JobInfo{ID: ID(), Kind: kind, State: state, Maker: a.ID, Platform: a.AppID == "", Expires: now.Add(24 * time.Hour).Unix()}}
}
func readJob(raw ports.Work) (job, error) {
	var w job
	if json.Unmarshal(raw.Payload, &w) != nil || !w.matchesRecord(raw) || !w.validPayload() {
		return job{}, domain.ErrUnavailable
	}
	return w, nil
}

func (w job) matchesRecord(r ports.Work) bool {
	return w.ID != "" && w.ID == r.ID && w.Revision > 0 && w.Revision == r.Revision &&
		w.State == r.State && w.Kind == r.Kind && w.Expires == r.Expires
}

func (w job) validPayload() bool {
	if !w.State.ValidFor(w.Kind) || w.Maker == "" || w.Rows < 0 || w.Expires <= 0 {
		return false
	}
	if w.Kind == domain.WorkExport {
		return w.Command == nil
	}
	if w.Command == nil || !w.Command.validShape() {
		return false
	}
	return w.Command.validReviewTargets(w.Maker)
}

func (w job) accessibleBy(a domain.Operator) bool {
	return a.Role == "owner" || a.ID == w.Maker && w.Platform == (a.AppID == "")
}

type jobWriter interface {
	SaveWork(ports.Work) error
	Audit(domain.Audit) error
}
type jobReader interface {
	ruleReader
	WorkList(ports.WorkFilter) ([]ports.Work, error)
}

func saveJob(source clock, t jobWriter, app, actor, action, reason string, w *job) error {
	w.Revision++
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	err = t.SaveWork(ports.Work{ID: w.ID, Kind: w.Kind, State: w.State, Expires: w.Expires, Revision: w.Revision - 1, Payload: data})
	if err != nil || action == "" {
		return err
	}
	return t.Audit(audit(source, app, actor, "work."+action, w.ID, reason))
}
func (s AccountsService) Jobs(t jobReader, a domain.Operator, cursor string) (JobPage, error) {
	page := JobPage{Items: []JobInfo{}, Viewer: a.ID, Owner: a.Role == "owner"}
	if cursor != "" && !canonicalID(cursor) {
		return page, domain.ErrInvalid
	}
	if !domain.ManagerRole(a.Role).CanWrite() {
		return page, domain.ErrForbidden
	}
	profile, e := s.effectiveProfile(t, a)
	if e != nil {
		return page, e
	}
	page.CanExport = profile == "default"
	filter := ports.WorkFilter{Before: cursor, Now: s.deps.Now().Unix()}
	if !page.Owner {
		if a.ID == "" {
			return page, domain.ErrForbidden
		}
		filter.Maker = a.ID
		filter.Platform = a.AppID == ""
		filter.ReviewsOnly = !page.CanExport
	}
	rows, err := t.WorkList(filter)
	if err != nil {
		return page, err
	}
	visible := rows[:min(len(rows), ports.WorkPageSize)]
	page.Items = make([]JobInfo, 0, len(visible))
	for _, r := range visible {
		w, e := readJob(r)
		if e != nil {
			return page, e
		}
		if w.accessibleBy(a) && (page.CanExport || w.Kind == domain.WorkReview) {
			page.Items = append(page.Items, w.JobInfo)
		} else {
			return JobPage{}, domain.ErrUnavailable
		}
	}
	if len(rows) > ports.WorkPageSize {
		page.Next = rows[ports.WorkPageSize-1].ID
	}
	return page, nil
}

func (s AccountsService) ChangeJob(t decisionTx, a domain.Operator, app string, c JobCommand) (JobInfo, error) {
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
	now := s.deps.Now()
	if c.Action == domain.RequestExport {
		if c.ID != "" || c.Revision != 0 || c.Days < 1 || c.Days > 90 {
			return zero, domain.ErrInvalid
		}
		n, e := t.ActiveReports(now.Unix())
		if e != nil {
			return zero, e
		}
		if n >= 4 {
			return zero, domain.ErrConflict
		}
		w := newJob(a, domain.WorkExport, domain.Queued, now)
		w.From = DayStart(now).AddDate(0, 0, 1-c.Days).Unix()
		w.To = now.Unix() + 1
		w.LastTime = w.From
		err := saveJob(s.deps, t, app, a.ID, string(c.Action), c.Reason, &w)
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
	if !w.accessibleBy(a) {
		return zero, domain.ErrForbidden
	}
	next, err := w.State.Transition(c.Action)
	if err != nil {
		return zero, err
	}
	if next == domain.Approved || next == domain.Rejected {
		if a.Role != "owner" || w.Maker == a.ID {
			return zero, domain.ErrForbidden
		}
	}
	if next == domain.Approved {
		if e = s.makerAllowed(t, app, w, w.Command.Action); e != nil {
			return zero, e
		}
		if e = s.applyUsersLocked(t, a, app, *w.Command); e != nil {
			return zero, e
		}
	}
	w.State = next
	e = saveJob(s.deps, t, app, a.ID, string(c.Action), c.Reason, &w)
	return w.JobInfo, e
}

type reportReader interface {
	ruleReader
	Work(string, bool) (ports.Work, error)
}

// CompletedReport authorizes the selected record again, independent of pagination.
func (s AccountsService) CompletedReport(t reportReader, a domain.Operator, id string) (JobInfo, error) {
	if !canonicalID(id) {
		return JobInfo{}, domain.ErrInvalid
	}
	if !domain.ManagerRole(a.Role).CanWrite() || a.ID == "" {
		return JobInfo{}, domain.ErrForbidden
	}
	if err := s.allowed(t, a, "work"); err != nil {
		return JobInfo{}, err
	}
	raw, err := t.Work(id, false)
	if err != nil {
		return JobInfo{}, err
	}
	w, err := readJob(raw)
	if err != nil {
		return JobInfo{}, err
	}
	if w.Kind != domain.WorkExport || w.State != domain.Completed || w.Expires <= s.deps.Now().Unix() || !w.accessibleBy(a) {
		return JobInfo{}, domain.ErrNotFound
	}
	return w.JobInfo, nil
}
