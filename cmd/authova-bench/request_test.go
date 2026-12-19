package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

func TestIntrospectionURL(t *testing.T) {
	a := domain.App{Issuer: "https://auth.example.test/a/key", Key: "key"}
	for _, origin := range []string{"", "http://localhost:18080/"} {
		target, err := introspectionURL(a, origin)
		if err != nil || !strings.HasSuffix(target, "/a/key/oauth/introspect") {
			t.Fatal("valid target rejected")
		}
	}
	for _, origin := range []string{"http://localhost:bad", "https://example.test/wrong", "http://localhost/?x"} {
		if _, err := introspectionURL(a, origin); err == nil {
			t.Fatal("invalid origin")
		}
	}
	a.Key = "other"
	if _, err := introspectionURL(a, "http://localhost:18080"); err == nil {
		t.Fatal("mismatched app")
	}
}

type responseStub struct {
	status int
	body   string
}

func (s responseStub) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Body.Close()
	return &http.Response{StatusCode: s.status, Body: io.NopCloser(strings.NewReader(s.body))}, nil
}

func TestIntrospectionCounting(t *testing.T) {
	const active = `{"active":true}`
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{200, active, true}, {401, active, false}, {200, `{"active":false}`, false},
		{200, active + active, false}, {200, active + strings.Repeat(" ", 1<<20), false}, {200, `{"active":`, false},
	} {
		c := &http.Client{Transport: responseStub{tc.status, tc.body}}
		status, ok := introspect(c, "http://localhost:18080/oauth/introspect", "fixture", "fixture", "fixture")
		if ok != tc.want || status != tc.status {
			t.Fatalf("status=%d length=%d counted=%v", status, len(tc.body), ok)
		}
	}
}

func TestWindowRotatesWithoutLosingCumulativeCounts(t *testing.T) {
	m := newMeasurements()
	m.observe(time.Millisecond, 200, true)
	m.observe(2*time.Millisecond, 503, false)
	one := m.window(time.Minute, time.Minute, 3)
	m.observe(time.Millisecond, 200, false)
	two := m.window(2*time.Minute, time.Minute, 4)
	if one["window_success"] != int64(1) || one["window_failed"] != int64(1) || two["window_success"] != int64(0) || two["window_failed"] != int64(1) || two["success"] != int64(1) || two["failed"] != int64(2) || m.totalLatency.count != 3 || m.statuses[200] != 2 {
		t.Fatal("inconsistent windows")
	}
}
