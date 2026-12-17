package application

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func TestManagementAccessMatrix(t *testing.T) {
	for _, role := range []string{"owner", "admin", "auditor"} {
		for _, app := range []string{"", "bound"} {
			for _, access := range []ManagementAccess{{}, {Private: true}, {Write: true}, {Private: true, Write: true}} {
				err := access.authorize(domain.Operator{Role: role, AppID: app})
				denied := role == "auditor" && (access.Write || app == "" && access.Private)
				if errors.Is(err, domain.ErrForbidden) != denied {
					t.Fatalf("%s %s %+v", role, app, access)
				}
			}
		}
	}
}

type batchReader struct {
	ports.AppTx
	id string
}

func (r batchReader) App() (domain.App, error) { return domain.App{ID: r.id}, nil }
func (r batchReader) Counters(int64, int64) (map[int64]map[string]int, error) {
	return map[int64]map[string]int{0: {"total": 5}}, nil
}
func (r batchReader) LiveSessionCount(int64) (int, error)             { return 2, nil }
func (r batchReader) RecentAudits(int64, int) ([]domain.Audit, error) { return nil, nil }

type batchManager struct {
	*Service
	actor   domain.Operator
	calls   int
	lastErr error
}

func (m *batchManager) AppManage(_ context.Context, _ string, s domain.Scope, a ManagementAccess, fn func(ports.AppTx, domain.Operator) error) error {
	if a != (ManagementAccess{Private: true}) {
		return domain.ErrInvalid
	}
	m.calls++
	if err := fn(batchReader{id: s.ID()}, m.actor); err != nil {
		return err
	}
	if m.calls == 2 {
		return m.lastErr
	}
	return nil
}
func TestReportBatchAdmission(t *testing.T) {
	id := ID()
	for _, ids := range [][]string{nil, {id, id}, {"bad"}, make([]string, maxReportApps+1)} {
		if validateBatch(ids, 7) == nil {
			t.Fatal("invalid batch")
		}
	}
	if validateBatch([]string{id}, 8) == nil {
		t.Fatal("invalid range")
	}
	actor := domain.Operator{ID: ID(), Role: "owner"}
	m := &batchManager{Service: &Service{}, actor: actor, lastErr: domain.ErrUnavailable}
	s := ReportingService{manager: m, deps: m}
	ids := []string{id, ID()}
	for _, other := range []domain.Operator{{ID: ID(), AppID: id, Role: "owner"}, {ID: ID(), Role: "auditor"}, {}} {
		if _, err := s.DashboardBatch(t.Context(), "", other, ids, 7); !errors.Is(err, domain.ErrForbidden) || m.calls != 0 {
			t.Fatal("scope bypass")
		}
	}
	rows, err := s.DashboardBatch(t.Context(), "", actor, ids, 7)
	if err != nil || len(rows) != 1 || rows[id].Total != 5 {
		t.Fatal("uncommitted data exposed")
	}
	m.calls = 0
	m.lastErr = domain.ErrUnauthenticated
	if rows, err = s.DashboardBatch(t.Context(), "", actor, ids, 30); rows != nil || !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatal("lost access disclosed partial data")
	}
	m.actor.ID = ID()
	if _, err = s.DashboardBatch(t.Context(), "", actor, ids, 90); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("operator changed")
	}
}

func TestReportRoundIsBoundedAndDrains(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	started := make(chan string, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runReportRound(ctx, []string{"slow", "peer", "later", "last"}, func(ctx context.Context, id string) {
			calls.Add(1)
			started <- id
			<-ctx.Done()
		})
	}()
	for range 2 {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("peer blocked")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("workers did not drain")
	}
	if calls.Load() != 2 {
		t.Fatal("worker budget or shutdown violated")
	}
}
