package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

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
	for _, other := range []domain.Operator{{ID: ID(), AppID: id, Role: "owner"}, {ID: ID(), Role: "auditor"}, {ID: ID(), Role: "unknown"}, {}} {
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
	for _, workers := range []int{1, 2} {
		t.Run(fmt.Sprint(workers), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls atomic.Int32
			started := make(chan string, 4)
			done := make(chan struct{})
			go func() {
				defer close(done)
				runReportRound(ctx, []string{"slow", "peer", "later", "last"}, workers, func(ctx context.Context, id string) {
					calls.Add(1)
					started <- id
					<-ctx.Done()
				})
			}()
			for range workers {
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
			if int(calls.Load()) != workers {
				t.Fatal("worker budget or shutdown violated")
			}
		})
	}
}

// The fake distinguishes a committed statistics snapshot from the subsequent
// fresh authority read. It never opens a database or substitutes for MySQL tests.
type dashboardBatchStore struct {
	ports.Store
	actor        domain.Operator
	transactions int
	reads        int
	window       ports.DashboardWindow
	summaries    map[string]ports.DashboardSummary
	queryErr     error
	authErr      error
	commitErr    map[int]error
	before       func(int)
}

func (s *dashboardBatchStore) ReadDashboardBatch(_ context.Context, _ []string, fn func(ports.DashboardBatchTx) error) error {
	s.transactions++
	if s.before != nil {
		s.before(s.transactions)
	}
	if err := fn((*dashboardBatchTx)(s)); err != nil {
		return err
	}
	return s.commitErr[s.transactions]
}

type dashboardBatchTx dashboardBatchStore

func (s *dashboardBatchTx) ManagementOperator(string, bool) (domain.Operator, error) {
	return s.actor, s.authErr
}
func (s *dashboardBatchTx) DashboardSummaries(_ []string, w ports.DashboardWindow) (map[string]ports.DashboardSummary, error) {
	s.reads++
	s.window = w
	return s.summaries, s.queryErr
}

type dashboardBatchManagerProbe struct {
	*Service
	fallback *batchManager
}

func (m *dashboardBatchManagerProbe) AppManage(ctx context.Context, token string, scope domain.Scope, access ManagementAccess, fn func(ports.AppTx, domain.Operator) error) error {
	return m.fallback.AppManage(ctx, token, scope, access, fn)
}

func newDashboardBatchProbe(t *testing.T) (ReportingService, *dashboardBatchStore, *batchManager, domain.Operator) {
	t.Helper()
	vault, err := secure.NewVault(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Operator{ID: ID(), Role: "owner", Status: "active"}
	store := &dashboardBatchStore{actor: actor, commitErr: make(map[int]error)}
	svc := &Service{Store: store, Vault: vault, now: func() time.Time { return time.Unix(1800000000, 0) }}
	fallback := &batchManager{Service: svc, actor: actor}
	manager := &dashboardBatchManagerProbe{Service: svc, fallback: fallback}
	return ReportingService{manager: manager, deps: svc}, store, fallback, actor
}

func TestDashboardBatchSnapshotAndIsolation(t *testing.T) {
	for _, days := range []int{7, 30, 90} {
		t.Run(fmt.Sprint(days), func(t *testing.T) {
			svc, store, fallback, actor := newDashboardBatchProbe(t)
			ids := []string{ID(), ID(), ID()}
			today := DayStart(svc.deps.Now())
			store.summaries = map[string]ports.DashboardSummary{
				ids[0]: {Counters: map[int64]map[string]int{0: {"total": 13, "email": 9}, today.Unix(): {"unique": 4, "latest": 3}}, Sessions: 2,
					Recent: []domain.Audit{{AppID: ids[0], Action: "synthetic.first", CreatedAt: svc.deps.Now()}}},
				ids[1]: {Counters: map[int64]map[string]int{0: {"total": 27}}, Sessions: 8},
				ID():   {Counters: map[int64]map[string]int{0: {"total": 999}}},
			}
			rows, err := svc.DashboardBatch(t.Context(), "synthetic", actor, ids, days)
			if err != nil || len(rows) != 2 || rows[ids[0]].Total != 13 || rows[ids[1]].Total != 27 ||
				rows[ids[0]].Sessions != 2 || rows[ids[1]].Sessions != 8 || rows[ids[0]].Channels["email"] != 9 ||
				rows[ids[0]].DAU != 4 || rows[ids[0]].MAU != 3 || len(rows[ids[0]].Days) != days || len(rows[ids[0]].Recent) != 1 {
				t.Fatalf("batch summary or isolation: %v", err)
			}
			if store.transactions != 2 || store.reads != 1 || fallback.calls != 0 ||
				store.window.From != today.AddDate(0, 0, 1-max(days, 30)).Unix() || store.window.Since != today.AddDate(0, 0, 1-days).Unix() {
				t.Fatal("batch used per-App reads or changed the report window")
			}
		})
	}
}

func TestDashboardBatchAuthorityAndPublication(t *testing.T) {
	for _, scenario := range []string{"entry revoked", "entry unavailable", "exit revoked", "exit role", "exit actor", "exit app", "exit disabled", "exit commit", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			svc, store, fallback, actor := newDashboardBatchProbe(t)
			id := ID()
			store.summaries = map[string]ports.DashboardSummary{id: {Counters: map[int64]map[string]int{0: {"total": 71}}}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want, reads := domain.ErrForbidden, 1
			switch scenario {
			case "entry revoked":
				store.authErr, want, reads = domain.ErrUnauthenticated, domain.ErrUnauthenticated, 0
			case "entry unavailable":
				store.authErr, want, reads = domain.ErrUnavailable, domain.ErrUnavailable, 0
			case "exit revoked":
				store.before = func(n int) {
					if n == 2 {
						store.authErr = domain.ErrUnauthenticated
					}
				}
				want = domain.ErrUnauthenticated
			case "exit role":
				store.before = func(n int) {
					if n == 2 {
						store.actor.Role = "admin"
					}
				}
			case "exit actor":
				store.before = func(n int) {
					if n == 2 {
						store.actor.ID = ID()
					}
				}
			case "exit app":
				store.before = func(n int) {
					if n == 2 {
						store.actor.AppID = id
					}
				}
			case "exit disabled":
				store.before = func(n int) {
					if n == 2 {
						store.actor.Status = "disabled"
					}
				}
			case "exit commit":
				store.commitErr[2], want = domain.ErrUnavailable, domain.ErrUnavailable
			case "cancelled":
				store.before = func(n int) {
					if n == 2 {
						cancel()
					}
				}
				want = context.Canceled
			}
			rows, err := svc.DashboardBatch(ctx, "synthetic", actor, []string{id}, 7)
			if rows != nil || !errors.Is(err, want) || store.reads != reads || fallback.calls != 0 {
				t.Fatalf("failed authority published statistics or downgraded: %v", err)
			}
		})
	}
}

func TestDashboardBatchUnavailableUsesOriginalPath(t *testing.T) {
	for _, failure := range []string{"query", "commit"} {
		t.Run(failure, func(t *testing.T) {
			svc, store, fallback, actor := newDashboardBatchProbe(t)
			ids := []string{ID(), ID()}
			store.summaries = map[string]ports.DashboardSummary{ids[0]: {Counters: map[int64]map[string]int{0: {"total": 999}}}}
			if failure == "query" {
				store.queryErr = domain.ErrUnavailable
			} else {
				store.commitErr[1] = domain.ErrUnavailable
			}
			fallback.lastErr = domain.ErrUnavailable
			rows, err := svc.DashboardBatch(t.Context(), "synthetic", actor, ids, 7)
			if err != nil || len(rows) != 1 || rows[ids[0]].Total != 5 || fallback.calls != 2 {
				t.Fatalf("fallback published failed snapshot or lost partial failure: %v", err)
			}
			fallback.calls = 0
			store.transactions = 0
			fallback.lastErr = domain.ErrUnauthenticated
			if rows, err := svc.DashboardBatch(t.Context(), "synthetic", actor, ids, 7); rows != nil || !errors.Is(err, domain.ErrUnauthenticated) {
				t.Fatal("fallback suppressed lost access")
			}
		})
	}
}
