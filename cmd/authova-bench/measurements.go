package main

import (
	"sync"
	"time"
)

// The window and cumulative counts describe the same set of completed calls.
// The final report reads these fields only after both producers and reporter exit.
type measurements struct {
	mu                          sync.Mutex
	success, failed             int64
	windowSuccess, windowFailed int64
	totalLatency                histogram
	windowLatency               *histogram
	statuses                    map[int]int
}

func (m *measurements) observe(elapsed time.Duration, status int, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.totalLatency.observe(elapsed.Microseconds())
	m.windowLatency.observe(elapsed.Microseconds())
	if ok {
		m.success++
		m.windowSuccess++
	} else {
		m.failed++
		m.windowFailed++
	}
	m.statuses[status]++
}

func (m *measurements) window(elapsed, interval time.Duration, dropped int64) map[string]any {
	// Rotate under the lock, then compute percentiles without blocking workers.
	next := new(histogram)
	m.mu.Lock()
	success, failed := m.success, m.failed
	good, bad := m.windowSuccess, m.windowFailed
	m.windowSuccess, m.windowFailed = 0, 0
	previous := m.windowLatency
	m.windowLatency = next
	m.mu.Unlock()
	return map[string]any{
		"elapsed_seconds": elapsed.Seconds(), "window_seconds": interval.Seconds(),
		"success": success, "failed": failed, "queue_dropped": dropped,
		"window_success": good, "window_failed": bad,
		"window_success_qps": float64(good) / interval.Seconds(),
		"window_latency_ms":  previous.summary(),
	}
}

func newMeasurements() *measurements {
	return &measurements{statuses: make(map[int]int), windowLatency: new(histogram)}
}
