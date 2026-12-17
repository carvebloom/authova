package sqlstore

import (
	"context"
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
	now := time.Now().Unix()
	args := []any{now, now, now, id, scope.ID(), client}
	decoder := &tx{store: s, ctx: ctx, app: scope.ID()}
	return decoder.scanIntrospection(client, s.db.QueryRowContext(ctx, introspectionQuery, args...))
}
