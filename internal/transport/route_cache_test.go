package transport

import (
	"context"
	"errors"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type routeProbeStore struct {
	ports.Store
	calls   atomic.Int64
	entered chan struct{}
	release chan struct{}
	failure error
}

func (s *routeProbeStore) RouteApp(ctx context.Context, key string) (domain.App, error) {
	s.calls.Add(1)
	select {
	case s.entered <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
		return domain.App{ID: "app", Key: key}, s.failure
	case <-ctx.Done():
		return domain.App{}, ctx.Err()
	}
}

func TestRoutingCacheCoalescesExpiredMetadata(t *testing.T) {
	store := &routeProbeStore{entered: make(chan struct{}, 1), release: make(chan struct{})}
	server := &Server{Service: &application.Service{Store: store}}
	var group sync.WaitGroup
	for n := 0; n < 32; n++ {
		group.Add(1)
		go func() {
			defer group.Done()
			r := httptest.NewRequest("POST", "/a/key/oauth/introspect", nil)
			r.SetPathValue("app_key", "key")
			app, err := server.routeApp(r)
			if err != nil || app.Key != "key" {
				t.Error("coalesced route failed", err)
			}
		}()
	}
	<-store.entered
	time.Sleep(20 * time.Millisecond) // Keep the leader blocked while concurrent misses arrive.
	close(store.release)
	group.Wait()
	if store.calls.Load() != 1 {
		t.Fatal("routing cache stampede", store.calls.Load())
	}
	server.routeMu.Lock()
	server.routes["key"] = routeEntry{app: domain.App{ID: "app", Key: "key"}, expires: time.Now().Add(-time.Second)}
	server.routeMu.Unlock()
	r := httptest.NewRequest("POST", "/a/key/oauth/introspect", nil)
	r.SetPathValue("app_key", "key")
	if _, err := server.routeApp(r); err != nil || store.calls.Load() != 2 {
		t.Fatal("expired route did not refresh", err)
	}
}

func TestRoutingWaiterCancellationDoesNotCancelLoader(t *testing.T) {
	store := &routeProbeStore{entered: make(chan struct{}, 1), release: make(chan struct{})}
	server := &Server{Service: &application.Service{Store: store}}
	r := httptest.NewRequest("POST", "/a/key/oauth/introspect", nil)
	r.SetPathValue("app_key", "key")
	done := make(chan error, 1)
	go func() { _, err := server.routeApp(r); done <- err }()
	<-store.entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := server.routeApp(r.WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(store.release)
	if err := <-done; err != nil || store.calls.Load() != 1 {
		t.Fatal("waiter poisoned metadata loader", err)
	}
	if len(server.routeLoads) != 0 {
		t.Fatal("route flight leaked")
	}
}

func TestLoginJoinsOnlyAnInflightRead(t *testing.T) {
	store := &routeProbeStore{release: make(chan struct{})}
	close(store.release)
	s := &Server{Service: &application.Service{Store: store}}
	s.routes = map[string]routeEntry{"key": {app: domain.App{ID: "stale"}, expires: time.Now().Add(time.Minute)}}
	inFlight := &routeLoad{done: make(chan struct{}), app: domain.App{ID: "concurrent"}}
	s.routeLoads = map[string]*routeLoad{"key": inFlight}
	r := httptest.NewRequest("GET", "/a/key/authorize", nil)
	r.SetPathValue("app_key", "key")
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	if _, err := s.routeApp(r.WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatal("login ignored cancellation", err)
	}
	close(inFlight.done)
	if a, err := s.routeApp(r); err != nil || a.ID != "concurrent" || store.calls.Load() != 0 {
		t.Fatal("did not join pending read")
	}
	delete(s.routeLoads, "key")
	for i := 1; i <= 2; i++ {
		a, err := s.routeApp(r)
		if err != nil || a.ID != "app" || store.calls.Load() != int64(i) || len(s.routeLoads) != 0 {
			t.Fatal("login reused cached routing state", i)
		}
	}
}
