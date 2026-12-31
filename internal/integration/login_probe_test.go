package integration

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/carvebloom/authova/internal/storage/sqlstore"
	"github.com/carvebloom/authova/internal/transport"
)

func configureLoginAdmission(t *testing.T, api *transport.Server, store *sqlstore.Store, slots int) {
	manager := resource.New(1024, slots, 32, store.LoadResourceLimits)
	var mu sync.Mutex
	counts := map[string]int{}
	observe := func(label string) {
		mu.Lock()
		counts[label]++
		mu.Unlock()
	}
	manager.ObserveWait = func(kind resource.Kind, outcome string, _ time.Duration) { observe(string(kind) + "_" + outcome) }
	manager.Observe = func(kind resource.Kind, reason string) { observe(string(kind) + "_rejected_" + reason) }
	store.ObserveTransaction = func(_ bool, d time.Duration, e error) {
		if d > time.Second {
			observe("slow_tx")
		}
		if errors.Is(e, domain.ErrUnavailable) {
			observe("db_unavailable")
		}
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		t.Logf("admissionStats=%v", counts)
	})
	store.Admission = manager
	api.Service.Resources = manager
	api.Resources = manager
	api.MaxInflight = 1024
}

type loginProbe struct {
	f                *fixture
	peer             *sqlstore.Store
	address          string
	passwordRequests [2]atomic.Int64
}

func newLoginProbe(t *testing.T, f *fixture) *loginProbe {
	p := &loginProbe{f: f}
	if *loginPeer {
		server, store := startReplicaSized(t, f, 32, *loginSlots, func(api *transport.Server, db *sqlstore.Store) {
			configureLoginAdmission(t, api, db, *loginSlots)
			api.Service.ObserveKDF = f.service.ObserveKDF
			api.Limiter = f.service.ChallengeLimiter
			api.Service.ChallengeLimiter = api.Limiter
		})
		p.address = server.Listener.Addr().String()
		p.peer = store
	}
	return p
}

func (p *loginProbe) stats() ports.PoolStats {
	s := p.f.store.Stats()
	if p.peer != nil {
		b := p.peer.Stats()
		s.Open += b.Open
		s.InUse += b.InUse
		s.Idle += b.Idle
		s.MaxOpen += b.MaxOpen
		s.WaitCount += b.WaitCount
		s.WaitSeconds += b.WaitSeconds
	}
	return s
}
func (p *loginProbe) verify(t *testing.T, n int) {
	if p.peer == nil {
		return
	}
	a, b := p.passwordRequests[0].Load(), p.passwordRequests[1].Load()
	t.Logf("passwordRequests=%d,%d", a, b)
	if a == 0 || b == 0 || a+b != int64(n) {
		t.Error("missing replica password requests")
	}
}

type alternatingCore struct {
	probe *loginProbe
	next  atomic.Uint64
}

func (p *loginProbe) transport(index int) http.RoundTripper {
	if p.peer == nil {
		return p.f.http.Transport
	}
	c := &alternatingCore{probe: p}
	// Adjacent actors use different Apps, so alternate pairs as well.
	c.next.Store(uint64(index / 2))
	return c
}

func (c *alternatingCore) RoundTrip(r *http.Request) (*http.Response, error) {
	p := c.probe
	if r.URL.Scheme+"://"+r.URL.Host != p.f.server.URL {
		return nil, errors.New("unexpected test origin")
	}
	idx := c.next.Add(1) % 2
	if strings.HasSuffix(r.URL.Path, "/password") {
		p.passwordRequests[idx].Add(1)
	}
	req := r.Clone(r.Context())
	if idx == 1 {
		req.URL.Host = p.address
	}
	resp, err := p.f.http.Transport.RoundTrip(req)
	if resp != nil {
		resp.Request = r
	}
	return resp, err
}

// Install after seeding so timing excludes account setup. Aggregate only
// durations, never credentials, identities or protocol payloads.
func (p *loginProbe) measure(t *testing.T) {
	var mu sync.Mutex
	samples := map[string][]time.Duration{}
	add := func(label string, d time.Duration) {
		mu.Lock()
		samples[label] = append(samples[label], d)
		mu.Unlock()
	}
	for _, db := range []*sqlstore.Store{p.f.store, p.peer} {
		if db == nil {
			continue
		}
		tx := db.ObserveTransaction
		db.ObserveTransaction = func(write bool, d time.Duration, e error) {
			if tx != nil {
				tx(write, d, e)
			}
			if write {
				add("write", d)
			} else {
				add("read", d)
			}
		}
		if m := db.Admission; m != nil {
			wait := m.ObserveWait
			m.ObserveWait = func(k resource.Kind, result string, d time.Duration) {
				if wait != nil {
					wait(k, result, d)
				}
				if result == "admitted" {
					add(string(k)+"_wait", d)
				}
			}
		}
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for label, v := range samples {
			slices.Sort(v)
			t.Logf("timing=%s count=%d p95=%v", label, len(v), v[(len(v)*95-1)/100])
		}
	})
}

func configureLoginLimits(t *testing.T, f *fixture) {
	t.Helper()
	for _, scope := range []domain.Scope{f.scope1, f.scope2} {
		if *loginAppSlots != domain.DefaultResourceLimits().KDFConcurrency {
			err := f.store.App(t.Context(), scope, true, func(tx ports.AppTx) error {
				a, err := tx.App()
				if err != nil {
					return err
				}
				limits := a.ResourceLimits()
				limits.KDFConcurrency = *loginAppSlots
				a.Resources = &limits
				a.Version++
				return tx.UpdateAppConfig(a)
			})
			if err != nil {
				t.Fatal("login profile configuration failed")
			}
			f.service.Resources.Invalidate(scope.ID())
		}
		limits, err := f.service.Resources.Limits(t.Context(), scope.ID())
		if err != nil || limits.KDFConcurrency != *loginAppSlots {
			t.Fatal("login profile readback failed")
		}
	}
	t.Logf("profile=managed slots=%d appSlots=%d", *loginSlots, *loginAppSlots)
}

var observeRoundTrip = flag.Bool("login-observe-rtt", false, "sample a dedicated MySQL ping connection outside the application pool")

// A disposable client on the same path measures driver, scheduler and server
// delay together. It never borrows a Core connection or retries failed pings.
func watchRoundTrip(t *testing.T, db *sql.DB) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	conn, err := db.Conn(ctx)
	if err != nil {
		cancel()
		t.Fatal("open latency observer")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer conn.Close()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		var delays []time.Duration
		for {
			select {
			case <-ctx.Done():
				if len(delays) != 0 {
					slices.Sort(delays)
					t.Logf("timing=mysql_ping count=%d p95=%v max=%v", len(delays), delays[(len(delays)*95-1)/100], delays[len(delays)-1])
				}
				return
			case <-ticker.C:
				start := time.Now()
				sample, stop := context.WithTimeout(ctx, 3*time.Second)
				err := conn.PingContext(sample)
				stop()
				if err != nil && ctx.Err() == nil {
					t.Error("latency observer failed")
					return
				}
				if err == nil {
					delays = append(delays, time.Since(start))
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
