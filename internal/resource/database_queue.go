package resource

import (
	"container/list"
	"context"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

type admissionQueue struct {
	list.List
	kind             Kind
	waiting          map[string]int
	timeout          time.Duration
	perSlot, ceiling int
}

func newQueue(kind Kind) admissionQueue {
	timeout := time.Second
	if kind == KDF {
		timeout = 3 * time.Second
	}
	return admissionQueue{kind: kind, waiting: make(map[string]int), timeout: timeout, perSlot: 32, ceiling: 128}
}

func (q *admissionQueue) invalidateLocked(app string) {
	for e := q.Front(); e != nil; {
		w := e.Value.(*waiter)
		e = e.Next()
		if w.app == app {
			w.err = domain.ErrRateLimit
			q.removeLocked(w)
			close(w.ready)
		}
	}
}

type waiter struct {
	ctx      context.Context
	app      string
	capacity int
	deadline time.Time
	ready    chan struct{}
	element  *list.Element
	granted  bool
	err      error
}

// Called with m.mu held; always unlocks before returning. A waiter owns no DB
// permit or connection. One App can fill at most half of the global queue.
func (m *Manager) waitLocked(ctx context.Context, q *admissionQueue, app string, capacity int, reason string) (func(), error) {
	globalBound := max(8, 8*m.global[Database])
	appBound := min(4*capacity, globalBound/2)
	if q.kind == KDF {
		// Waiters hold HTTP slots, never Argon2 memory. Cap the backlog even
		// on large hosts and leave room for other applications.
		globalBound = min(q.ceiling, q.perSlot*m.business[KDF])
		appBound = min(q.perSlot*capacity, globalBound/2)
	}
	if q.Len() >= globalBound || q.waiting[app] >= appBound {
		m.mu.Unlock()
		m.observeWait(q.kind, "queue_full", 0)
		return nil, m.rejectWait(q.kind, reason)
	}
	timeout := q.timeout
	// Absorb short pool-wide stalls on large servers. Keep the shorter
	// per-App and metadata deadlines and always honor caller cancellation.
	if q.kind == Database && reason == "shared" && m.business[HTTP] >= 512 {
		timeout = 2 * time.Second
	}
	started := time.Now()
	w := &waiter{ctx: ctx, app: app, capacity: capacity, deadline: started.Add(timeout), ready: make(chan struct{})}
	w.element = q.PushBack(w)
	q.waiting[app]++
	m.mu.Unlock()
	timer := time.NewTimer(time.Until(w.deadline))
	defer timer.Stop()
	select {
	case <-w.ready:
	case <-ctx.Done():
	case <-timer.C:
	}
	m.mu.Lock()
	if w.element != nil {
		q.removeLocked(w)
	}
	granted, err := w.granted, w.err
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	m.mu.Unlock()
	if err != nil {
		if granted {
			m.release(app, q.kind)()
		}
		outcome := "cancelled"
		if ctx.Err() == nil {
			outcome = "policy_changed"
			_ = m.reject(q.kind, "app")
		}
		m.observeWait(q.kind, outcome, time.Since(started))
		return nil, err
	}
	if !granted {
		m.observeWait(q.kind, "timeout", time.Since(started))
		return nil, m.rejectWait(q.kind, reason)
	}
	m.observeWait(q.kind, "admitted", time.Since(started))
	return m.release(app, q.kind), nil
}

func (m *Manager) observeWait(kind Kind, outcome string, duration time.Duration) {
	if m.ObserveWait != nil {
		m.ObserveWait(kind, outcome, duration)
	}
}

func (q *admissionQueue) removeLocked(w *waiter) {
	q.Remove(w.element)
	w.element = nil
	q.waiting[w.app]--
	if q.waiting[w.app] == 0 {
		delete(q.waiting, w.app)
	}
}

// Preserve FIFO within the app while giving other queued apps the next turn.
// Only the bounded login queue rotates. DB reservations retain global FIFO.
func (q *admissionQueue) yieldApp(app string) {
	if len(q.waiting) < 2 || q.waiting[app] == 0 {
		return
	}
	remaining := q.waiting[app]
	for e := q.Front(); remaining > 0 && e != nil; {
		next := e.Next()
		if e.Value.(*waiter).app == app {
			q.MoveToBack(e)
			remaining--
		}
		e = next
	}
}

// FIFO among eligible database waiters. A full App cannot block another App; management
// never joins this queue. Reservation is atomic with releasing the old permit,
// so a fresh stream of introspection requests cannot starve an older refresh.
func (m *Manager) dispatchLocked(q *admissionQueue) {
	for element := q.Front(); element != nil; {
		// No waiter can use the management reserve. Deadlines and cancellation
		// have their own wakeups, so do not rescan a saturated queue.
		if m.total[q.kind] >= m.global[q.kind] || m.appTotal[q.kind] >= m.business[q.kind] {
			return
		}
		w := element.Value.(*waiter)
		element = element.Next()
		if err := w.ctx.Err(); err != nil {
			w.err = err
			q.removeLocked(w)
			close(w.ready)
			continue
		}
		if !time.Now().Before(w.deadline) {
			q.removeLocked(w)
			close(w.ready)
			continue
		}
		if entry := m.cache[w.app]; entry != nil {
			select {
			case <-entry.ready:
				if entry.err == nil {
					limit := entry.limits.DBConcurrency
					if q.kind == KDF {
						limit = entry.limits.KDFConcurrency
					}
					w.capacity = min(w.capacity, limit)
				}
			default:
			}
		}
		if m.rejectionLocked(w.app, q.kind, w.capacity) == "" {
			m.acquireLocked(w.app, q.kind)
			w.granted = true
			q.removeLocked(w)
			if q.kind == KDF {
				q.yieldApp(w.app)
				element = q.Front()
			}
			close(w.ready)
		}
	}
}

// A full or expired login queue is temporary capacity pressure. A revoked
// policy is handled separately and never becomes a retryable login error.
func (m *Manager) rejectWait(kind Kind, reason string) error {
	err := m.reject(kind, reason)
	if kind == KDF {
		return domain.ErrKDFCapacity
	}
	return err
}
