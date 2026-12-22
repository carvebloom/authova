// Package application owns identity and management use cases and transaction boundaries.
package application

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/carvebloom/authova/internal/secure"
	"github.com/google/uuid"
)

type Service struct {
	ObserveReport         func(time.Duration, error)
	ChallengeLimiter      ports.RateLimiter
	ObserveChallengeLimit func(string)
	ObserveKDF            func(time.Duration, error)
	Resources             *resource.Manager
	ConsoleOrigin         string
	UpstreamClient        *http.Client
	Store                 ports.Store
	Vault                 *secure.Vault
	BaseURL               string
	Insecure              bool
	kdf                   chan struct{}
	kdfQueue              chan struct{}
	now                   func() time.Time
	dummy                 string
}

func New(store ports.Store, vault *secure.Vault, base string, insecure bool, budget int, options ...Option) (*Service, error) {
	if budget < 1 || budget > 512 {
		return nil, domain.ErrInvalid
	}
	dummy, e := secure.HashPassword(secure.Random(32))
	if e != nil {
		return nil, e
	}
	service := &Service{Store: store, Vault: vault, BaseURL: strings.TrimRight(base, "/"), ConsoleOrigin: "http://127.0.0.1:18090", Insecure: insecure, kdf: make(chan struct{}, budget), kdfQueue: make(chan struct{}, budget*4), dummy: dummy, UpstreamClient: secure.PublicHTTPClient(insecure)}
	for _, option := range options {
		option(service)
	}
	return service, nil
}
func ID() string { return uuid.Must(uuid.NewV7()).String() }
func (s *Service) Digest(app, purpose, value string) string {
	return s.Vault.Digest(app+":"+purpose, value)
}
func (s *Service) withKDF(ctx context.Context, fn func() error) (err error) {
	started := time.Now()
	defer func() {
		if s.ObserveKDF != nil {
			s.ObserveKDF(time.Since(started), err)
		}
	}()
	if s.Resources != nil {
		release, err := s.Resources.Acquire(ctx, resource.App(ctx), resource.KDF)
		if err != nil {
			return err
		}
		defer release()
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", domain.ErrUnavailable, ctx.Err())
	}
	select {
	case s.kdfQueue <- struct{}{}:
		defer func() { <-s.kdfQueue }()
	default:
		return domain.ErrUnavailable
	}
	select {
	case s.kdf <- struct{}{}:
		defer func() { <-s.kdf }()
		if ctx.Err() != nil {
			return fmt.Errorf("%w: %w", domain.ErrUnavailable, ctx.Err())
		}
		return fn()
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", domain.ErrUnavailable, ctx.Err())
	}
}
func (s *Service) HashPassword(ctx context.Context, p string) (h string, e error) {
	if !secure.ValidPassword(p) {
		return "", domain.ErrInvalid
	}
	e = s.withKDF(ctx, func() error { h, e = secure.HashPassword(p); return e })
	return
}
func (s *Service) CheckPassword(ctx context.Context, p, h string) error {
	if h == "" {
		h = s.dummy
	}
	return s.withKDF(ctx, func() error {
		if !secure.CheckPassword(p, h) {
			return domain.ErrUnauthenticated
		}
		return nil
	})
}
func audit(source clock, app, actor, action, subject string, reasons ...string) domain.Audit {
	event := domain.Audit{ID: ID(), AppID: app, ActorID: actor, Action: action, SubjectID: subject, CreatedAt: source.Now().UTC()}
	if len(reasons) > 0 {
		event.Reason = reasons[0]
	}
	return event
}

// AuditEvent uses the same business clock as the operation that records it.
func (s *Service) AuditEvent(app, actor, action, subject string, reasons ...string) domain.Audit {
	return audit(s, app, actor, action, subject, reasons...)
}
