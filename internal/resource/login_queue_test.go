package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

func waitForLogin(t *testing.T, m *Manager, ctx context.Context, app string) <-chan admissionResult {
	t.Helper()
	m.mu.Lock()
	before := m.loginQueue.Len()
	m.mu.Unlock()
	out := make(chan admissionResult, 1)
	go func() { release, err := m.AcquireLogin(ctx, app); out <- admissionResult{release, err} }()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		m.mu.Lock()
		ready := m.loginQueue.Len() == before+1
		m.mu.Unlock()
		if ready {
			return out
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("login did not queue")
	return nil
}

func TestLoginQueueIsolationAndPolicyChange(t *testing.T) {
	m := New(64, 3, 8, func(context.Context, string) (domain.ResourceLimits, error) {
		l := domain.DefaultResourceLimits()
		l.KDFConcurrency = 1
		return l, nil
	})
	ctx := context.Background()
	hold, err := m.AcquireLogin(ctx, "busy")
	if err != nil {
		t.Fatal(err)
	}
	first := waitForLogin(t, m, ctx, "busy")
	second := waitForLogin(t, m, ctx, "busy")
	peer, err := m.AcquireLogin(ctx, "peer")
	if err != nil {
		t.Fatal("peer blocked", err)
	}
	admin, err := m.AcquireLogin(WithManagement(ctx), "busy")
	if err != nil {
		t.Fatal("lost management reserve", err)
	}
	if _, err = m.Acquire(ctx, "busy", KDF); !errors.Is(err, domain.ErrRateLimit) {
		t.Fatal("ordinary KDF did not fail fast", err)
	}
	db, err := m.Acquire(ctx, "busy", Database)
	if err != nil {
		t.Fatal(err)
	}
	db()
	hold()
	a := <-first
	if a.err != nil {
		t.Fatal(a.err)
	}
	m.Invalidate("busy")
	if b := <-second; !errors.Is(b.err, domain.ErrRateLimit) || b.release != nil {
		t.Fatal("invalidated waiter granted")
	}
	a.release()
	a.release()
	peer()
	admin()
	if len(m.apps) != 0 || len(m.loginQueue.waiting) != 0 || m.total[KDF] != 0 {
		t.Fatal("permit leak")
	}
}

func TestLoginBacklogBoundCancellationAndTimeout(t *testing.T) {
	m := New(64, 2, 8, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hold, err := m.AcquireLogin(ctx, "busy")
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	for _, app := range []string{"busy", "peer"} {
		for i := 0; i < 16; i++ {
			w := waitForLogin(t, m, ctx, app)
			defer func() {
				if r := <-w; !errors.Is(r.err, context.Canceled) || r.release != nil {
					t.Error("cancelled waiter retained")
				}
			}()
		}
		if _, err := m.AcquireLogin(ctx, app); !errors.Is(err, domain.ErrKDFCapacity) {
			t.Fatal("per app bound", err)
		}
	}
	if _, err := m.AcquireLogin(ctx, "extra"); !errors.Is(err, domain.ErrKDFCapacity) {
		t.Fatal("global bound", err)
	}
	cancel()
}

func TestLoginQueueDeadline(t *testing.T) {
	m := New(32, 2, 8, nil)
	m.loginQueue.timeout = 10 * time.Millisecond
	ctx := context.Background()
	hold, err := m.AcquireLogin(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	var observed bool
	m.ObserveWait = func(k Kind, reason string, d time.Duration) {
		observed = k == KDF && reason == "timeout" && d >= m.loginQueue.timeout
	}
	if _, err = m.AcquireLogin(ctx, "other"); !errors.Is(err, domain.ErrKDFCapacity) || !observed {
		t.Fatal("timeout not reported", err)
	}
	if m.loginQueue.Len() != 0 || len(m.loginQueue.waiting) != 0 {
		t.Fatal("expired waiter retained")
	}
}

func TestManagedBurstQueuePreservesHeadroom(t *testing.T) {
	m := New(1024, 4, 32, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for _, app := range []string{"a", "a", "b"} {
		release, err := m.AcquireLogin(ctx, app)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	var pending []<-chan admissionResult
	for _, app := range []string{"a", "b"} {
		for i := 0; i < 120; i++ {
			pending = append(pending, waitForLogin(t, m, ctx, app))
		}
		if _, err := m.AcquireLogin(ctx, app); !errors.Is(err, domain.ErrKDFCapacity) {
			t.Fatal("missing per-application bound", err)
		}
	}
	if _, err := m.AcquireLogin(ctx, "c"); !errors.Is(err, domain.ErrKDFCapacity) {
		t.Fatal("missing total bound", err)
	}
	release, err := m.Acquire(WithManagement(ctx), "", KDF)
	if err != nil {
		t.Fatal("admin reserve consumed", err)
	}
	release()
	cancel()
	for _, out := range pending {
		if r := <-out; r.release != nil || !errors.Is(r.err, context.Canceled) {
			t.Fatal("cancelled waiter leaked")
		}
	}
	if m.loginQueue.Len() != 0 || m.total[KDF] != 3 {
		t.Fatal("unexpected resource count")
	}
}

func TestLoginTurnsPreserveFIFOAndManagementSlot(t *testing.T) {
	m := New(64, 2, 8, nil)
	ctx := t.Context()
	hold, err := m.AcquireLogin(ctx, "initial")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := m.AcquireLogin(WithManagement(ctx), "")
	if err != nil {
		t.Fatal(err)
	}
	defer admin()
	var pending []<-chan admissionResult
	for _, name := range []string{"busy", "busy", "busy", "peer", "peer", "third"} {
		pending = append(pending, waitForLogin(t, m, ctx, name))
	}
	hold()
	for _, index := range []int{0, 3, 5, 1, 4, 2} {
		select {
		case r := <-pending[index]:
			if r.err != nil {
				t.Fatal(r.err)
			}
			r.release()
		case <-time.After(time.Second):
			t.Fatalf("waiter %d missed its turn", index)
		}
	}
}
