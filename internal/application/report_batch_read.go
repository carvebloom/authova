package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type dashboardBatchManager interface {
	readDashboardBatch(context.Context, string, domain.Operator, []string, time.Time, int) (map[string]Report, bool, error)
}

// readDashboardBatch preserves one statistics snapshot and publishes it only
// after both its commit and a fresh, separate authority transaction succeed.
func (s *Service) readDashboardBatch(ctx context.Context, token string, actor domain.Operator, ids []string, now time.Time, days int) (map[string]Report, bool, error) {
	store, ok := s.Store.(ports.DashboardBatchStore)
	if !ok || strings.Count(token, ".") == 2 {
		return nil, false, nil
	}
	if token == "" {
		return nil, true, domain.ErrUnauthenticated
	}
	access := ManagementAccess{Private: true}
	digest := s.Vault.Digest("management-token", token)
	authorityFailed := false
	verify := func(tx ports.DashboardBatchTx) error {
		current, err := tx.ManagementOperator(digest, false)
		if errors.Is(err, domain.ErrNotFound) {
			err = domain.ErrUnauthenticated
		}
		if err == nil && (current.AppID != "" || current.ID != actor.ID || current.Role != actor.Role || current.Status != "active") {
			err = domain.ErrForbidden
		}
		if err == nil {
			err = access.authorize(current)
		}
		if err != nil {
			authorityFailed = true
		}
		return err
	}
	window := dashboardWindow(now, days)
	var summaries map[string]ports.DashboardSummary
	err := store.ReadDashboardBatch(ctx, ids, func(tx ports.DashboardBatchTx) error {
		if err := verify(tx); err != nil {
			return err
		}
		var err error
		summaries, err = tx.DashboardSummaries(ids, window)
		return err
	})
	if err != nil {
		// Discard every batch result before falling back. Failed authority,
		// cancellation and other fatal errors must never take a downgrade path.
		if !authorityFailed && ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
			!errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrUnauthenticated) &&
			(errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrNotFound)) {
			return nil, false, nil
		}
		return nil, true, err
	}
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	// The statistics transaction is now committed. This separate read cannot
	// reuse its RR snapshot and sees role/session revocation committed meanwhile.
	if err := store.ReadDashboardBatch(ctx, nil, verify); err != nil {
		return nil, true, err
	}
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	out := make(map[string]Report, len(ids))
	for _, id := range ids {
		summary, ok := summaries[id]
		if !ok {
			continue
		}
		out[id] = renderDashboard(summary, window, days)
	}
	return out, true, nil
}
