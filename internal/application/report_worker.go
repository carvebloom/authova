package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Report rows are observed in batches, not a long-lived snapshot. The
// checkpoint and aggregate advance in the same locked MySQL transaction.
func (s *Service) ProcessReports(ctx context.Context, scope domain.Scope) error {
	return s.Store.App(ctx, scope, true, func(t ports.AppTx) error {
		app, err := t.App()
		if err != nil {
			return err
		}
		if app.Status != "active" {
			return nil
		}
		raw, err := t.NextWork(s.Now().Unix())
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		w, err := readJob(raw)
		if err != nil {
			return err
		}
		if w.Kind != "export" || w.State != "queued" {
			return domain.ErrUnavailable
		}
		if err = s.makerAllowed(t, scope.ID(), w, "work"); errors.Is(err, domain.ErrForbidden) {
			w.State = "canceled"
			return saveJob(t, scope.ID(), "report-worker", "cancel", "manager access revoked", &w)
		} else if err != nil {
			return err
		}
		const batch = 5000
		rows, err := t.AccountFacts(w.LastID, w.LastTime, w.To, batch+1)
		if err != nil {
			return err
		}
		if w.Days == nil {
			w.Days = map[string]Totals{}
		}
		for _, r := range rows[:min(batch, len(rows))] {
			day := time.Unix(r.Created, 0).In(ReportingZone).Format(time.DateOnly)
			v := w.Days[day]
			v.Total++
			if r.Disabled {
				v.Disabled++
			}
			if r.MFA {
				v.MFA++
			}
			if r.Appeal {
				v.Appeals++
			}
			if r.Risk {
				v.Risk++
			}
			w.Days[day] = v
			w.Rows++
			w.LastID = r.ID
			w.LastTime = r.Created
		}
		if len(rows) > batch {
			return saveJob(t, scope.ID(), "", "", "", &w)
		}
		w.State = "completed"
		return saveJob(t, scope.ID(), "report-worker", "complete", "aggregate ready", &w)
	})
}

func (s *Service) RunReports(ctx context.Context) {
	cursor := ""
	delay := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = 3 * time.Second
		var ids []string
		err := s.Store.Platform(ctx, false, func(p ports.PlatformTx) error { var e error; ids, e = p.ReportApps(cursor, s.Now().Unix()); return e })
		if err != nil {
			slog.Warn("reports.poll_failed")
			continue
		}
		if len(ids) == 0 {
			cursor = ""
			continue
		}
		delay = 250 * time.Millisecond
		for _, id := range ids {
			cursor = id
			scope, e := domain.AppScope(id)
			if e != nil || s.ProcessReports(ctx, scope) != nil {
				delay = 3 * time.Second
				slog.Warn("reports.batch_failed")
			}
		}
		if len(ids) < 50 {
			cursor = ""
		}
	}
}
