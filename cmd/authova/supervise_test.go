package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestAllModeWaitsForPeerAndKeepsFailure(t *testing.T) {
	fail := errors.New("worker invariant")
	stopped := make(chan struct{})
	e := supervise(context.Background(), func(context.Context) error { return fail }, func(ctx context.Context) error { <-ctx.Done(); close(stopped); return ctx.Err() })
	if !errors.Is(e, fail) {
		t.Fatal("worker failure lost")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("peer not stopped")
	}
}

func TestWorkerPeerPanicCancelsAndJoins(t *testing.T) {
	const canary = "private-panic-canary"
	stopped := make(chan struct{})
	err := supervise(t.Context(), func(ctx context.Context) error { <-ctx.Done(); close(stopped); return ctx.Err() }, func(context.Context) error { panic(canary) })
	if err == nil || strings.Contains(err.Error(), canary) {
		t.Fatal("missing failure or disclosed panic")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("peer did not drain")
	}
}
