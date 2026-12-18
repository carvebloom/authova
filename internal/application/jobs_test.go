package application

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func storedJob(t testing.TB, w job) ports.Work {
	t.Helper()
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	return ports.Work{ID: w.ID, Revision: w.Revision, Expires: w.Expires, Kind: w.Kind, State: w.State, Payload: data}
}

func TestStoredApprovalBoundaries(t *testing.T) {
	now := time.Unix(1000, 0)
	maker := domain.Operator{ID: ID(), Role: "owner"}
	w := newJob(maker, domain.WorkReview, domain.Pending, now)
	w.Revision = 1
	target := UserTarget{ID: ID(), Epoch: 1}
	cmd := UserCommand{Action: "disable", Targets: []UserTarget{target}, Reason: "test", Until: 999}
	w.Command = &cmd
	if _, err := readJob(storedJob(t, w)); err != nil || validateCommand(cmd, now) != domain.ErrInvalid {
		t.Fatal("past deadline must remain readable but cannot execute")
	}
	for name, mutate := range map[string]func(*job){
		"empty command":    func(j *job) { j.Command = nil },
		"invalid state":    func(j *job) { j.State = domain.Queued },
		"mixed payload":    func(j *job) { j.State = domain.Queued; j.Kind = domain.WorkExport },
		"unknown":          func(j *job) { j.Command.Action = "other"; j.Command.Until = 0 },
		"duplicate":        func(j *job) { j.Command.Targets = []UserTarget{target, target} },
		"self":             func(j *job) { j.Maker = target.ID },
		"invalid revision": func(j *job) { j.Revision = 0 },
	} {
		bad := w
		c := cmd
		bad.Command = &c
		mutate(&bad)
		if _, err := readJob(storedJob(t, bad)); err != domain.ErrUnavailable {
			t.Errorf("accepted %s", name)
		}
	}
	for _, action := range []string{"other", "management", "work"} {
		if _, err := (&Service{}).Accounts().SubmitUsers(nil, maker, "app", UserCommand{Action: action}); err != domain.ErrInvalid {
			t.Errorf("accepted %s", action)
		}
	}
	if permits("default", "unknown") != domain.ErrForbidden || permits("", "enable") != domain.ErrForbidden {
		t.Fatal("unknown permission")
	}
}

type pageReader struct {
	rules, lists int
	filter       ports.WorkFilter
	rows         []ports.Work
}

func (p *pageReader) Rule(string, bool) (ports.Rule, error) {
	p.rules++
	return ports.Rule{Profile: "default"}, nil
}
func (p *pageReader) WorkList(f ports.WorkFilter) ([]ports.Work, error) {
	p.lists++
	p.filter = f
	return p.rows, nil
}

func jobPageFixture(t testing.TB) (AccountsService, domain.Operator, *pageReader) {
	actor := domain.Operator{Role: "admin", ID: ID(), AppID: ID()}
	p := new(pageReader)
	now := time.Unix(1000, 0)
	for range ports.WorkPageSize + 1 {
		w := newJob(actor, domain.WorkExport, domain.Queued, now)
		w.Revision = 1
		p.rows = append(p.rows, storedJob(t, w))
	}
	return (&Service{now: func() time.Time { return now }}).Accounts(), actor, p
}

func TestJobPageReadBudgetAndScope(t *testing.T) {
	s, a, p := jobPageFixture(t)
	cursor := ID()
	page, err := s.Jobs(p, a, cursor)
	if err != nil || len(page.Items) != ports.WorkPageSize || page.Next != page.Items[ports.WorkPageSize-1].ID {
		t.Fatal("page boundary", err)
	}
	if p.rules != 1 || p.lists != 1 || p.filter != (ports.WorkFilter{Maker: a.ID, Before: cursor, Now: 1000}) {
		t.Fatal("expected one rule and one scoped page read")
	}
	a.AppID = ""
	if _, err = s.Jobs(p, a, ""); err != domain.ErrUnavailable {
		t.Fatal("same identifier in different scope")
	}
}

func BenchmarkJobPage(b *testing.B) {
	s, a, p := jobPageFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := s.Jobs(p, a, ""); err != nil {
			b.Fatal(err)
		}
	}
}
