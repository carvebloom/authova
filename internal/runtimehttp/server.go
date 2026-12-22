// Package runtimehttp hosts protocol handlers within Kratos without re-encoding their wire responses.
package runtimehttp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/carvebloom/authova/internal/diagnostic"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewServer constructs the exact transport used by production and HTTP integration tests.
func NewServer(server *http.Server) *khttp.Server {
	// Authova's request middleware owns the configured budget. Kratos defaults
	// to one second, which would race the one-second DB admission queue and
	// turn a deterministic quota rejection into a dependency failure.
	h := khttp.NewServer(khttp.Address(server.Addr), khttp.StrictSlash(false), khttp.Timeout(0))
	// Register the existing protocol router as one handler: OAuth, OIDC and WebAuthn
	// must retain their established methods, errors, headers and response encoding.
	h.HandlePrefix("/", diagnostic.HTTPGuard(server.Handler))
	h.Server.ReadHeaderTimeout = server.ReadHeaderTimeout
	h.Server.ReadTimeout = server.ReadTimeout
	h.Server.WriteTimeout = server.WriteTimeout
	h.Server.IdleTimeout = server.IdleTimeout
	h.Server.MaxHeaderBytes = server.MaxHeaderBytes
	return h
}

func Serve(ctx context.Context, server *http.Server) error {
	return serve(ctx, server, 0, 25*time.Second, nil)
}

// ServeReady gives upstreams time to observe failed readiness while stale
// routes still work. The supervisor owns signals, only Shutdown owns draining.
func ServeReady(ctx context.Context, server *http.Server, check func(context.Context) error) error {
	return serve(ctx, server, 5*time.Second, 25*time.Second, check)
}

func serve(ctx context.Context, server *http.Server, delay, timeout time.Duration, check func(context.Context) error) error {
	ln, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	return run(ctx, ln, server, delay, timeout, check)
}

func run(ctx context.Context, ln net.Listener, server *http.Server, delay, timeout time.Duration, check func(context.Context) error) error {
	h := NewServer(server).Server
	if check != nil {
		h.Handler = probes(ctx, h.Handler, check)
	}
	// Do not use the signal context as HTTP BaseContext. Client disconnects
	// and per-request deadlines must still cancel individual handlers.
	done := make(chan error, 1)
	go func() { done <- h.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	if delay > 0 {
		select {
		case err := <-done:
			return err
		case <-time.After(delay):
		}
	}
	drain, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := h.Shutdown(drain)
	if err != nil {
		err = errors.Join(err, h.Close())
	}
	if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	return err
}

func probes(lifetime context.Context, next http.Handler, check func(context.Context) error) http.Handler {
	// One short shared result per process bounds public probe traffic.
	var mu sync.Mutex
	var until time.Time
	var healthy bool
	ready := func() bool {
		mu.Lock()
		defer mu.Unlock()
		if lifetime.Err() != nil {
			return false
		}
		if time.Now().After(until) {
			ctx, cancel := context.WithTimeout(lifetime, 2*time.Second)
			defer cancel()
			healthy = check(ctx) == nil && ctx.Err() == nil
			until = time.Now().Add(250 * time.Millisecond)
		}
		return healthy && lifetime.Err() == nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path != "/healthz" && path != "/startupz" && path != "/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" && r.Method != "HEAD" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if path == "/readyz" {
			if !ready() {
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte(`{"status":"unavailable"}`))
				return
			}
			w.Write([]byte(`{"status":"ready"}`))
			return
		}
		w.Write([]byte(`{"status":"ok"}`))
	})
}
