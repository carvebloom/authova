package sqlstore

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent/app"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/google/uuid"
)

var _ ports.DashboardBatchStore = (*Store)(nil)

// Only the existing platform management lane may aggregate across Apps.
// Acquire(ctx, app, Database) already maps that lane to the platform budget;
// ordinary scoped callers retain their per-App admission and fallback path.
func (s *Store) ReadDashboardBatch(ctx context.Context, ids []string, fn func(ports.DashboardBatchTx) error) error {
	if !resource.IsManagement(ctx) {
		return domain.ErrUnavailable
	}
	if len(ids) > ports.MaxDashboardApps {
		return domain.ErrInvalid
	}
	return s.platformTransaction(ctx, false, func(t *platformTx) error {
		return fn(&dashboardBatchTx{platform: t, ids: append([]string(nil), ids...)})
	})
}

type dashboardBatchTx struct {
	platform *platformTx
	ids      []string
}

func (p *dashboardBatchTx) ManagementOperator(digest string, lock bool) (domain.Operator, error) {
	if lock {
		return domain.Operator{}, domain.ErrForbidden
	}
	return p.platform.ManagementOperator(digest, false)
}

func dashboardWindowValid(ids []string, w ports.DashboardWindow) bool {
	if len(ids) == 0 || len(ids) > ports.MaxDashboardApps || w.From < 0 || w.To < w.From ||
		w.To-w.From > 89*86400 || w.Since < w.From || w.Since > w.To || w.At < w.To || w.At-w.To >= 86400 {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		u, err := uuid.Parse(id)
		if err != nil || u == uuid.Nil || u.String() != id || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// DashboardSummaries executes four bounded queries in the caller's snapshot.
// Malformed App/audit payloads omit only their App; statement/scan errors abort
// the batch so the caller can use the original per-App partial-failure path.
func (p *dashboardBatchTx) DashboardSummaries(ids []string, w ports.DashboardWindow) (map[string]ports.DashboardSummary, error) {
	if !slices.Equal(ids, p.ids) {
		return nil, domain.ErrForbidden
	}

	if p.platform.write || p.platform.app != "" {
		return nil, domain.ErrForbidden
	}
	if !dashboardWindowValid(ids, w) {
		return nil, domain.ErrInvalid
	}
	apps, err := p.platform.entities().App.Query().Where(app.IDIn(ids...)).Limit(len(ids)).All(p.platform.ctx)
	if err != nil {
		return nil, classify(err)
	}
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	out := make(map[string]ports.DashboardSummary, len(apps))
	for _, row := range apps {
		if !requested[row.ID] {
			return nil, domain.ErrForbidden
		}
		if _, err := appDomain(row); err != nil {
			if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrUnavailable) {
				continue
			}
			return nil, err
		}
		out[row.ID] = ports.DashboardSummary{Counters: make(map[int64]map[string]int), Recent: []domain.Audit{}}
	}
	// Only valid Apps enter any statistics or encrypted audit query. Keep request
	// order stable so failures and tests do not depend on map iteration order.
	valid := make([]string, 0, len(out))
	args := make([]any, 0, len(out)+2)
	for _, id := range ids {
		if _, ok := out[id]; ok {
			valid = append(valid, id)
			args = append(args, id)
		}
	}
	if len(valid) == 0 {
		return out, nil
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(valid)), ",")
	if err := p.platform.dashboardCounters(out, in, append(args, w.From, w.To)); err != nil {
		return nil, err
	}
	if err := p.platform.dashboardSessions(out, in, append(args, w.At)); err != nil {
		return nil, err
	}
	if err := p.platform.dashboardRecent(out, valid, w.Since); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *platformTx) dashboardCounters(out map[string]ports.DashboardSummary, in string, args []any) error {
	rows, err := p.rows(`SELECT app_id,bucket,metric,SUM(amount)
 FROM ops_counts WHERE app_id IN (`+in+`)
 AND (bucket=0 OR bucket BETWEEN ? AND ?)
 GROUP BY app_id,bucket,metric`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, metric string
		var day int64
		var amount int
		if err := rows.Scan(&id, &day, &metric, &amount); err != nil {
			return classify(err)
		}
		summary, ok := out[id]
		if !ok {
			return domain.ErrForbidden
		}
		if summary.Counters[day] == nil {
			summary.Counters[day] = make(map[string]int)
		}
		summary.Counters[day][metric] = amount
	}
	return classify(rows.Err())
}

func (p *platformTx) dashboardSessions(out map[string]ports.DashboardSummary, in string, args []any) error {
	rows, err := p.rows("SELECT app_id,COUNT(*) FROM sessions WHERE app_id IN ("+in+") AND status='active' AND expires_at>? GROUP BY app_id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return classify(err)
		}
		summary, ok := out[id]
		if !ok {
			return domain.ErrForbidden
		}
		summary.Sessions = count
		out[id] = summary
	}
	return classify(rows.Err())
}

func (p *platformTx) dashboardRecent(out map[string]ports.DashboardSummary, ids []string, since int64) error {
	parts := make([]string, len(ids))
	args := make([]any, 0, 3*len(ids))
	for i, id := range ids {
		parts[i] = "(SELECT app_id,id,created_at,payload FROM audit_events WHERE app_id=? AND created_at>=? ORDER BY created_at DESC,id DESC LIMIT ?)"
		args = append(args, id, since, ports.MaxDashboardEvents)
	}
	rows, err := p.rows("SELECT app_id,id,created_at,payload FROM ("+strings.Join(parts, " UNION ALL ")+") AS dashboard_recent ORDER BY app_id,created_at DESC,id DESC", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	for rows.Next() {
		var id, eventID string
		var created int64
		var payload []byte
		if err := rows.Scan(&id, &eventID, &created, &payload); err != nil {
			return classify(err)
		}
		if !requested[id] {
			return domain.ErrForbidden
		}
		summary, ok := out[id]
		if !ok { // An earlier corrupt event already excluded this App.
			continue
		}
		bound := *p.tx
		bound.app = id
		var event domain.Audit
		if err := bound.open("audit", payload, &event); err != nil {
			if errors.Is(err, domain.ErrUnavailable) {
				delete(out, id)
				continue
			}
			return err
		}
		if event.AppID != id || event.ID != eventID || event.CreatedAt.Unix() != created || created < since || len(summary.Recent) >= ports.MaxDashboardEvents {
			delete(out, id)
			continue
		}
		summary.Recent = append(summary.Recent, event)
		out[id] = summary
	}
	return classify(rows.Err())
}
