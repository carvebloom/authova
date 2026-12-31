package sqlstore

import (
	"context"
	"database/sql"
	"sync/atomic"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/observability"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"

	"go.opentelemetry.io/otel/attribute"
)

var _ ports.IntrospectionReader = (*Store)(nil)

// ReadIntrospection keeps authority reads on the primary and releases the DB
// connection before JWT verification and HTTP encoding. MySQL uses one MVCC
// statement in autocommit mode.
func (s *Store) ReadIntrospection(ctx context.Context, scope domain.Scope, client, id string) (requester domain.Client, token domain.TokenState, live bool, err error) {
	if scope.ID() == "" {
		return requester, token, false, domain.ErrForbidden
	}
	if s.Admission != nil {
		release, e := s.Admission.Acquire(ctx, scope.ID(), resource.Database)
		if e != nil {
			return requester, token, false, e
		}
		defer release()
	}
	started := time.Now()
	ctx, span := observability.Start(ctx, "db.introspection", attribute.String("db.system.name", s.dialect))
	defer func() {
		observability.End(span, err)
		if s.ObserveTransaction != nil {
			s.ObserveTransaction(false, time.Since(started), err)
		}
	}()
	stmt, err := s.introspectionStatement(ctx)
	if err != nil {
		return requester, token, false, classify(err)
	}
	now := s.now().Unix()
	args := []any{now, now, now, id, scope.ID(), client}
	decoder := &tx{store: s, ctx: ctx, app: scope.ID()}
	return decoder.scanIntrospection(client, stmt.QueryRowContext(ctx, args...))
}

// Prepare on first use, not Open: a migration store may point at an empty DB.
// Never cache an error or block a caller on another request's context. A DB
// statement is concurrency-safe and database/sql re-prepares on new connections.
func (s *Store) introspectionStatement(ctx context.Context) (*sql.Stmt, error) {
	return s.prepareRead(ctx, &s.introspection, introspectionQuery)
}

func (s *Store) prepareRead(ctx context.Context, slot *atomic.Pointer[sql.Stmt], query string) (*sql.Stmt, error) {
	if stmt := slot.Load(); stmt != nil {
		return stmt, nil
	}
	stmt, err := s.db.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	if slot.CompareAndSwap(nil, stmt) {
		return stmt, nil
	}
	if err = stmt.Close(); err != nil {
		return nil, err
	}
	return slot.Load(), nil
}
