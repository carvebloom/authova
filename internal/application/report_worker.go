package application

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type reportStoreCapability interface {
	ReportBatch(context.Context, domain.Scope, func(ports.ReportWorkerTx) error) error
}

func (s ReportingService) withReportTx(ctx context.Context, scope domain.Scope, fn func(ports.ReportWorkerTx) error) error {
	if store, ok := s.store.(reportStoreCapability); ok {
		return store.ReportBatch(ctx, scope, fn)
	}
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error { return fn(t) })
}

// Report rows are observed in batches, not a long-lived snapshot. The
// checkpoint and aggregate advance in the same locked MySQL transaction.
func (s ReportingService) ProcessReports(ctx context.Context, scope domain.Scope) error {
	return s.processReports(ctx, scope, &ports.Work{})
}
func (s ReportingService) processReports(ctx context.Context, scope domain.Scope, selected *ports.Work) error {
	return s.withReportTx(ctx, scope, func(t ports.ReportWorkerTx) error {
		return s.advanceReport(t, scope, selected)
	})
}

func (s ReportingService) advanceReport(t ports.ReportBatchTx, scope domain.Scope, selected *ports.Work) error {
	app, err := t.App()
	if err != nil {
		return err
	}
	if app.Status != "active" {
		return nil
	}
	raw, err := t.NextWork(s.deps.Now())
	*selected = raw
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
	if w.Kind != domain.WorkExport || w.State != domain.Queued {
		return domain.ErrUnavailable
	}
	if err = s.policy.makerAllowed(t, scope.ID(), w, "work"); errors.Is(err, domain.ErrForbidden) {
		w.State = domain.Canceled
		return saveJob(s.deps, t, scope.ID(), "report-worker", "cancel", "manager access revoked", &w)
	} else if err != nil {
		return err
	}
	batch := s.batchRows
	rows, err := t.AccountFacts(w.LastID, w.LastTime, w.To, batch+1)
	if err != nil {
		return err
	}
	w.accumulate(rows[:min(batch, len(rows))])
	if len(rows) > batch {
		return saveJob(s.deps, t, scope.ID(), "", "", "", &w)
	}
	w.State = domain.Completed
	return saveJob(s.deps, t, scope.ID(), "report-worker", "complete", "aggregate ready", &w)
}

// ReportSchedule applies only to the background worker. The receiver is a
// value so tuning one worker cannot change other users of the service.
type ReportSchedule struct {
	BatchRows, Workers int
	ActivePoll         time.Duration
}

func (s ReportingService) RunReports(ctx context.Context, schedule ReportSchedule) {
	// Fail closed if a caller outside the CLI supplies an unvalidated budget.
	if schedule.BatchRows < 100 || schedule.BatchRows > ports.MaxReportRowsPerBatch ||
		schedule.Workers < 1 || schedule.Workers > 2 ||
		schedule.ActivePoll < 250*time.Millisecond || schedule.ActivePoll > 3*time.Second {
		slog.Error("reports.invalid_schedule")
		return
	}
	s.batchRows = schedule.BatchRows
	cursor := ""
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		ids, err := s.reportApps(ctx, cursor)
		if err != nil || len(ids) == 0 {
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Warn("reports.poll_failed")
			} else {
				cursor = ""
			}
			timer.Reset(3 * time.Second)
			continue
		}
		cursor = ids[len(ids)-1]
		runReportRound(ctx, ids, schedule.Workers, func(ctx context.Context, id string) {
			scope, e := domain.AppScope(id)
			if e != nil || s.runBatch(ctx, scope) != nil {
				slog.Warn("reports.batch_failed")
			}
		})
		if len(ids) < ports.ReportAppPageSize {
			cursor = ""
		}
		timer.Reset(schedule.ActivePoll)
	}
}

// Bound queue discovery separately from each application transaction.
func (s ReportingService) reportApps(ctx context.Context, cursor string) ([]string, error) {
	poll, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var ids []string
	err := s.store.Platform(poll, false, func(p ports.PlatformTx) error {
		var e error
		ids, e = p.ReportApps(cursor, s.deps.Now())
		return e
	})
	return ids, err
}

// AccountFacts is ordered by (created_at,user_id). Format once per reporting day.
func (w *job) accumulate(rows []ports.AccountFact) {
	if w.Days == nil {
		w.Days = map[string]Totals{}
	}
	var day string
	var end int64
	for _, r := range rows {
		if day == "" || r.Created >= end {
			start := DayStart(time.Unix(r.Created, 0))
			day = start.Format(time.DateOnly)
			end = start.AddDate(0, 0, 1).Unix()
		}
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
}

func (s ReportingService) runBatch(ctx context.Context, scope domain.Scope) error {
	batch, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var selected ports.Work
	start := time.Now()
	err := s.processReports(batch, scope, &selected)
	if s.observeReport != nil {
		s.observeReport(time.Since(start), err)
	}
	if err == nil || selected.ID == "" || ctx.Err() != nil {
		return err
	}
	// No replay here. Only the scheduling timestamp may move, under the original revision.
	guard, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	if e := s.withReportTx(guard, scope, func(t ports.ReportWorkerTx) error {
		return t.DeferWork(selected.ID, selected.Revision, s.deps.Now().Add(30*time.Second).UnixMicro())
	}); e != nil && !errors.Is(e, domain.ErrConflict) {
		slog.Warn("reports.defer_failed")
	}
	return err
}

// Each application gets one batch per round. Limit concurrency across apps
// and join all work before polling again or releasing the store.
func runReportRound(ctx context.Context, ids []string, workers int, run func(context.Context, string)) {
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range min(workers, len(ids)) {
		wg.Go(func() {
			for id := range jobs {
				if ctx.Err() == nil {
					run(ctx, id)
				}
			}
		})
	}
	defer wg.Wait()
	defer close(jobs)
	for _, id := range ids {
		select {
		case jobs <- id:
		case <-ctx.Done():
			return
		}
	}
}
