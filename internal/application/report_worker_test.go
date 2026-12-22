package application

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type reportStore struct {
	ports.Store
	tx *reportFixture
}

func (s reportStore) App(_ context.Context, _ domain.Scope, _ bool, fn func(ports.AppTx) error) error {
	return fn(s.tx)
}

type reportFixture struct {
	ports.AppTx
	work          ports.Work
	observed      int
	expectedLimit int
	deferred      int
	selectedAt    time.Time
	role          string
}

func (f *reportFixture) App() (domain.App, error)                    { return domain.App{Status: "active"}, nil }
func (f *reportFixture) CurrentManager(string, bool) (string, error) { return f.role, nil }
func (f *reportFixture) NextWork(now time.Time) (ports.Work, error) {
	f.selectedAt = now
	return f.work, nil
}
func (f *reportFixture) SaveWork(w ports.Work) error {
	if w.Revision != f.work.Revision {
		return domain.ErrConflict
	}
	w.Revision++
	f.work = w
	return nil
}
func (f *reportFixture) Audit(domain.Audit) error { return nil }
func (f *reportFixture) AccountFacts(after string, from, to int64, limit int) ([]ports.AccountFact, error) {
	f.observed++
	want := f.expectedLimit
	if want == 0 {
		want = 5001
	}
	if from != 100 || to != 200 || limit != want {
		return nil, domain.ErrInvalid
	}
	var out []ports.AccountFact
	for i := 1; i <= 5001; i++ {
		id := fmt.Sprintf("%06d", i)
		if after < id {
			out = append(out, ports.AccountFact{ID: id, Created: 100, MFA: true})
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}
func TestReportResumesInTimestampTieAndChecksRole(t *testing.T) {
	scope, _ := domain.AppScope(ID())
	for _, revoke := range []bool{true, false} {
		f := &reportFixture{role: "owner"}
		s := Service{Store: reportStore{tx: f}}
		w := newJob(domain.Operator{ID: ID()}, "export", "queued", time.Now())
		w.LastTime = 100
		w.From = 100
		w.To = 200
		if e := saveJob(&s, f, scope.ID(), "", "", "", &w); e != nil {
			t.Fatal(e)
		}
		if e := s.Reporting().ProcessReports(context.Background(), scope); e != nil {
			t.Fatal(e)
		}
		check, e := readJob(f.work)
		if e != nil || check.Rows != 5000 || check.State != "queued" || check.LastID != "005000" {
			t.Fatal("checkpoint not committed")
		}
		if revoke {
			f.role = "auditor"
		}
		if e = s.Reporting().ProcessReports(context.Background(), scope); e != nil {
			t.Fatal(e)
		}
		check, e = readJob(f.work)
		if e != nil {
			t.Fatal(e)
		}
		if revoke {
			if check.State != "canceled" || f.observed != 1 {
				t.Fatal("processed after demotion")
			}
		} else if check.State != "completed" || check.Rows != 5001 || check.Days["1970-01-01"].MFA != 5001 {
			t.Fatal("lost or duplicated row")
		}
	}
}

func TestDailyBatchBoundaryAndAllocation(t *testing.T) {
	midnight := DayStart(time.Now()).Unix()
	rows := make([]ports.AccountFact, 5000)
	for i := range rows {
		rows[i] = ports.AccountFact{Created: midnight - 1, Disabled: true}
	}
	rows[4999] = ports.AccountFact{Created: midnight, ID: "last", MFA: true, Appeal: true, Risk: true}
	var w job
	n := testing.AllocsPerRun(10, func() { w = job{}; w.accumulate(rows) })
	if n > 12 || w.LastID != "last" || w.Rows != 5000 || len(w.Days) != 2 || w.Days[time.Unix(midnight, 0).In(ReportingZone).Format(time.DateOnly)] != (Totals{Total: 1, MFA: 1, Appeals: 1, Risk: 1}) {
		t.Fatalf("batch allocations %v, rows %d", n, w.Rows)
	}
}
func BenchmarkReportBatch(b *testing.B) {
	rows := make([]ports.AccountFact, 5000)
	for i := range rows {
		rows[i].Created = 1700000000 + int64(i)
	}
	b.ReportAllocs()
	for b.Loop() {
		var w job
		w.accumulate(rows)
	}
}

func (f *reportFixture) DeferWork(id string, revision, until int64) error {
	if id != f.work.ID || revision != f.work.Revision || until != f.selectedAt.Add(30*time.Second).UnixMicro() {
		return domain.ErrInvalid
	}
	f.deferred++
	return nil
}
func TestFailedReportDelaysOnlySelectedRevision(t *testing.T) {
	scope, _ := domain.AppScope(ID())
	f := &reportFixture{work: ports.Work{ID: ID(), Revision: 2, Payload: []byte("malformed")}}
	now := time.Unix(1710000000, 987654321)
	s := Service{Store: reportStore{tx: f}, now: func() time.Time { return now }}
	if err := s.Reporting().runBatch(context.Background(), scope); err != domain.ErrUnavailable || f.deferred != 1 || !f.selectedAt.Equal(now) || f.observed != 0 || f.work.Revision != 2 {
		t.Fatal("invalid report retried or checkpoint advanced")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Reporting().runBatch(ctx, scope); err == nil || f.deferred != 1 {
		t.Fatal("cancellation must not schedule a write")
	}
}

func TestSmallReportBatchPreservesLookahead(t *testing.T) {
	scope, _ := domain.AppScope(ID())
	f := &reportFixture{role: "owner", expectedLimit: 101}
	service := Service{Store: reportStore{tx: f}}
	worker := service.Reporting()
	worker.batchRows = 100
	w := newJob(domain.Operator{ID: ID()}, domain.WorkExport, domain.Queued, time.Now())
	w.From, w.LastTime, w.To = 100, 100, 200
	if err := saveJob(&service, f, scope.ID(), "", "", "", &w); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"000100", "000200"} {
		if err := worker.ProcessReports(t.Context(), scope); err != nil {
			t.Fatal(err)
		}
		got, err := readJob(f.work)
		if err != nil || got.State != domain.Queued || got.LastID != want || got.Rows != 100*f.observed {
			t.Fatalf("unexpected checkpoint after %d batches", f.observed)
		}
	}
}

type pollProbe struct {
	ports.Store
	observed context.Context
	write    bool
}

func (p *pollProbe) Platform(ctx context.Context, write bool, _ func(ports.PlatformTx) error) error {
	p.observed, p.write = ctx, write
	return domain.ErrUnavailable
}

func TestReportDiscoveryBudget(t *testing.T) {
	for _, budget := range []time.Duration{time.Second, time.Minute} {
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		probe := new(pollProbe)
		service := ReportingService{store: probe}
		ids, err := service.reportApps(ctx, "")
		latest := time.Now().Add(15 * time.Second)
		deadline, ok := probe.observed.Deadline()
		parent, _ := ctx.Deadline()
		if !ok || deadline.After(latest) || deadline.After(parent) || probe.write || err != domain.ErrUnavailable || len(ids) != 0 || probe.observed.Err() == nil || ctx.Err() != nil {
			t.Fatal("discovery must retain errors and release its own read deadline")
		}
		cancel()
	}
}
