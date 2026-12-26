package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRouterObservation(t *testing.T) {
	var r router
	defer r.switchTo(destination{})
	mux := r.status()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	r.withdraw("insufficient_votes")
	if get("/readyz").Code != 503 || !strings.Contains(get("/metrics").Body.String(), `reason="insufficient_votes"`) {
		t.Fatal("missing refusal")
	}
	r.publish(t.Context(), destination{"private-node", "private-id"}, "")
	r.withdraw("timeout")
	r.publish(t.Context(), destination{"other", "second"}, "")
	body := get("/metrics").Body.String()
	if get("/readyz").Code != 200 || !strings.Contains(body, "writer_changes_total 1") || strings.Contains(body, "private") || strings.Contains(body, "other") {
		t.Fatal("wrong or unsafe metrics")
	}
}
func TestRouterRecoveryClock(t *testing.T) {
	var m metrics
	now := time.Now()
	m.transition(destination{"a", "v1"}, now)
	m.transition(destination{}, now)
	m.transition(destination{}, now.Add(time.Second))
	m.transition(destination{"a", "v1"}, now.Add(2*time.Second))
	if m.changes != 0 || m.recovery != 2*time.Second {
		t.Fatal("brief loss was counted as a new leader or reset clock")
	}
}

func TestRouterTemplate(t *testing.T) {
	for _, kind := range []string{"mysql", "valkey"} {
		f, err := os.Open("../../deploy/ha/" + kind + ".json")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var c config
		d := json.NewDecoder(f)
		d.DisallowUnknownFields()
		if err = d.Decode(&c); err != nil {
			t.Fatal(err)
		}
		if c.Kind != kind || c.validate() != nil || c.MetricsListen == "" {
			t.Fatal("template mismatch")
		}
		for _, addr := range []string{"0.0.0.0:8080", c.Listen, "127.0.0.1:0"} {
			c.MetricsListen = addr
			if c.validate() == nil {
				t.Fatal("unsafe monitoring address")
			}
		}
	}
}

// An elected writer can disappear even while no probes complete. The timer
// must independently close existing streams and stop renewing the old route.
func TestLeaseExpiresWithOpenStreams(t *testing.T) {
	var r router
	defer r.switchTo(destination{})
	a, b := net.Pipe()
	defer b.Close()
	r.active = map[net.Conn]net.Conn{a: nil}
	r.current = destination{"node", "v1"}
	r.switchTo(r.current)
	if err := b.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected closed lease, got %v", err)
	}
	s, n, ok := r.snapshot()
	if n != 0 || ok || s.reason != "expired" {
		t.Fatal("expired lease remained available")
	}
}
