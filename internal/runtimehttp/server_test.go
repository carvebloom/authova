package runtimehttp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestShutdownWaitsForInflightResponse(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	server := &http.Server{Addr: address, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-release; w.Write([]byte("committed")) })}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, server) }()
	responseDone := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 2 * time.Second}
		for attempt := 0; attempt < 100; attempt++ {
			response, err := client.Get("http://" + address)
			if err == nil {
				response.Body.Close()
				responseDone <- nil
				return
			}
			time.Sleep(time.Millisecond)
		}
		responseDone <- context.DeadlineExceeded
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("listener unavailable")
	}
	cancel()
	select {
	case <-done:
		t.Fatal("process returned before inflight handler drained")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if err := <-responseDone; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDrainReadinessAndRequestLifetime(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-r.Context().Done():
			w.WriteHeader(499)
		case <-release:
			w.WriteHeader(201)
		}
	})
	go func() {
		done <- run(ctx, ln, &http.Server{Handler: h}, 300*time.Millisecond, time.Second, func(context.Context) error { return nil })
	}()
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	status := func(path string) int {
		r, e := client.Get("http://" + ln.Addr().String() + path)
		if e != nil {
			return 0
		}
		_, readErr := io.Copy(io.Discard, r.Body)
		if r.Body.Close() != nil || readErr != nil {
			return 0
		}
		return r.StatusCode
	}
	if status("/readyz") != 200 {
		t.Fatal("startup")
	}
	result := make(chan int, 1)
	go func() { result <- status("/operation") }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("no request")
	}
	cancel()
	if status("/readyz") != 503 || status("/healthz") != 200 {
		t.Fatal("withdrawal must precede listener close")
	}
	close(release)
	if got := <-result; got != 201 {
		t.Fatalf("inflight interrupted: %d", got)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if status("/healthz") != 0 {
		t.Fatal("listener remains open")
	}
}

func TestForcedDrainReturnsDeadline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { cancel(); <-r.Context().Done() })
	done := make(chan error, 1)
	go func() { done <- run(ctx, ln, &http.Server{Handler: h}, 0, 30*time.Millisecond, nil) }()
	c := http.Client{Timeout: time.Second}
	if resp, err := c.Get("http://" + ln.Addr().String()); err == nil {
		resp.Body.Close()
		t.Fatal("stalled operation completed")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown stalled")
	}
}

func TestProbeBoundaries(t *testing.T) {
	for _, available := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		h := probes(ctx, http.NotFoundHandler(), func(ctx context.Context) error {
			calls++
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("unbounded readiness")
			}
			if !available {
				return errors.New("private dependency detail")
			}
			return nil
		})
		check := func(method, path string, want int) {
			t.Helper()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
			if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
			}
			if want == 503 && w.Body.String() != `{"status":"unavailable"}` {
				t.Fatal("unexpected error body")
			}
		}
		check("HEAD", "/startupz", 200)
		check("GET", "/healthz", 200)
		check("POST", "/readyz", 405)
		if calls != 0 {
			t.Fatal("non-readiness traffic reached dependencies")
		}
		want := 503
		if available {
			want = 200
		}
		check("GET", "/readyz", want)
		cancel()
		check("GET", "/readyz", 503)
		check("GET", "/healthz", 200)
		if calls != 1 {
			t.Fatal("shutdown should bypass dependency checks")
		}
	}
}
