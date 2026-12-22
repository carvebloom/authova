package application

import (
	"context"
	"errors"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

const maxReportApps = ports.MaxDashboardApps

func validateBatch(ids []string, days int) error {
	if len(ids) == 0 || len(ids) > maxReportApps || !validReportPeriod(days) {
		return domain.ErrInvalid
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !canonicalID(id) || seen[id] {
			return domain.ErrInvalid
		}
		seen[id] = true
	}
	return nil
}

// DashboardBatch is a platform-only read. Recheck the operator in each
// transaction. Never include uncommitted results or suppress lost access.
func (s ReportingService) DashboardBatch(ctx context.Context, token string, actor domain.Operator, ids []string, days int) (map[string]Report, error) {
	access := ManagementAccess{Private: true}
	if actor.AppID != "" || actor.ID == "" || access.authorize(actor) != nil {
		return nil, domain.ErrForbidden
	}
	if err := validateBatch(ids, days); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := s.deps.Now()
	if reader, ok := s.manager.(dashboardBatchManager); ok {
		if rows, handled, err := reader.readDashboardBatch(ctx, token, actor, ids, now, days); handled {
			return rows, err
		}
	}
	out := make(map[string]Report, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scope, err := domain.AppScope(id)
		if err != nil {
			return nil, err
		}
		var result Report
		err = s.manager.AppManage(ctx, token, scope, access, func(tx ports.AppTx, current domain.Operator) error {
			if current.AppID != "" || current.ID != actor.ID || current.Role != actor.Role {
				return domain.ErrForbidden
			}
			app, e := tx.App()
			if e != nil {
				return e
			}
			if app.ID != id {
				return domain.ErrForbidden
			}
			result, e = Dashboard(tx, now, days)
			return e
		})
		if err == nil {
			out[id] = result
			continue
		}
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrUnavailable) {
			continue
		}
		return nil, err
	}
	return out, nil
}
