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
	work     ports.Work
	observed int
	role     string
}

func (f *reportFixture) App() (domain.App, error)                    { return domain.App{Status: "active"}, nil }
func (f *reportFixture) CurrentManager(string, bool) (string, error) { return f.role, nil }
func (f *reportFixture) NextWork(int64) (ports.Work, error)          { return f.work, nil }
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
	if from != 100 || to != 200 || limit != 5001 {
		return nil, domain.ErrInvalid
	}
	var out []ports.AccountFact
	for i := 1; i <= 5001; i++ {
		id := fmt.Sprintf("%06d", i)
		if after < id {
			out = append(out, ports.AccountFact{ID: id, Created: 100, MFA: true})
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
		if e := saveJob(f, scope.ID(), "", "", "", &w); e != nil {
			t.Fatal(e)
		}
		if e := s.ProcessReports(context.Background(), scope); e != nil {
			t.Fatal(e)
		}
		check, e := readJob(f.work)
		if e != nil || check.Rows != 5000 || check.State != "queued" || check.LastID != "005000" {
			t.Fatal("checkpoint not committed")
		}
		if revoke {
			f.role = "auditor"
		}
		if e = s.ProcessReports(context.Background(), scope); e != nil {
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
