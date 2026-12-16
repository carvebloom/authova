package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/carvebloom/authova/console/internal/diagnostic"
)

func (b *bff) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(http.ErrAbortHandler)
			}
			diagnostic.Panic(r.Context(), "console", v)
			panic(http.ErrAbortHandler)
		}
	}()
	concurrency := b.inflight.Add(1)
	defer b.inflight.Add(-1)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(b.upstreamContext(ctx))
	b.securityHeaders(w)
	r = r.WithContext(diagnostic.WithRequest(r.Context(), w.Header().Get("X-Request-ID")))

	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	maximum := b.maxInflight
	if maximum <= 0 {
		maximum = 256
	}
	if r.URL.Path != "/healthz" && concurrency > maximum {
		w.Header().Set("Retry-After", "1")
		problem(w, 503, "dependency_unavailable")
		return
	}
	if r.URL.Path == "/app/callback" && r.Method == "GET" {
		b.appCallback(w, r)
		return
	}
	if r.URL.Path == "/bff/app-login" {
		b.appLogin(w, r)
		return
	}
	if r.URL.Path == "/healthz" {
		response(w, 200, map[string]string{"status": "ok"})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/bff/") {
		b.serveAssets(w, r)
		return
	}
	if r.Method != "GET" && r.Header.Get("Origin") != b.origin {
		problem(w, 403, "forbidden")
		return
	}
	if r.URL.Path == "/bff/login" && r.Method == "POST" {
		b.login(w, r)
		return
	}
	s, id, e := b.load(r)
	if e != nil {
		if errors.Is(e, errSessionMissing) {
			problem(w, 401, "authentication_required")
		} else {
			diagnostic.Log(r.Context(), "console", "query", e)
			problem(w, 503, "dependency_unavailable")
		}
		return
	}
	if r.URL.Path != "/bff/logout" {
		s, e = b.refreshSession(r, id, s)
	}
	if e != nil {
		if errors.Is(e, errSessionMissing) {
			problem(w, 401, "authentication_required")
		} else {
			diagnostic.Log(r.Context(), "console", "upstream", e)
			problem(w, 503, "authentication_refresh_failed")
		}
		return
	}
	if r.Method != "GET" && r.Header.Get("X-CSRF-Token") != s.CSRF {
		problem(w, 403, "forbidden")
		return
	}
	if r.URL.Path == "/bff/me" && r.Method == "GET" {
		b.currentOperator(w, r, s, id)
		return
	}
	if r.URL.Path == "/bff/logout" && r.Method == "POST" {
		b.logout(w, r, s, id)
		return
	}
	b.proxyManagement(w, r, s, id)
}
