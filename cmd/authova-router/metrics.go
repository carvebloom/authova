package main

import (
	"fmt"
	"net/http"
	"time"
)

// Metrics use a closed vocabulary. Never export peer addresses, credentials,
// server UUIDs or raw dependency errors.
type metrics struct {
	rounds, rejected, saturated, changes, dialFailures, probeClients uint64
	lastWriter                                                       destination
	unavailableSince                                                 time.Time
	recovery, roundTime                                              time.Duration
	reason                                                           string
}

func (m *metrics) transition(next destination, now time.Time) {
	if next.address == "" {
		if m.unavailableSince.IsZero() {
			m.unavailableSince = now
		}
		return
	}
	if m.lastWriter.address != "" && next != m.lastWriter {
		m.changes++
	}
	if !m.unavailableSince.IsZero() {
		m.recovery = now.Sub(m.unavailableSince)
		m.unavailableSince = time.Time{}
	}
	m.lastWriter = next
	m.reason = "ready"
}

func (r *router) snapshot() (metrics, int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.stats
	if r.draining {
		s.reason = "draining"
	}
	return s, len(r.active), r.current.address != "" && !r.draining
}

func (r *router) status() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if _, _, up := r.snapshot(); !up {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		s, n, up := r.snapshot()
		available := 0
		if up {
			available = 1
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, `authova_router_writer_available %d
authova_router_connection_limit %d
authova_router_connections %d
authova_router_no_writer_rejections_total %d
authova_router_capacity_rejections_total %d
authova_router_dial_failures_total %d
authova_router_writer_changes_total %d
authova_router_last_recovery_seconds %g
authova_router_probe_rounds_total %d
authova_router_last_probe_seconds %g
authova_router_probe_clients_total %d
authova_router_state{reason="%s"} 1
`, available, r.policy.defaults().MaxConnections, n, s.rejected, s.saturated, s.dialFailures, s.changes, s.recovery.Seconds(), s.rounds, s.roundTime.Seconds(), s.probeClients, s.reason)
	})
	return mux
}
