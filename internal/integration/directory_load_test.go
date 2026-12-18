package integration

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Each writer owns one synthetic account. Count changes independently of SQL
// so the final report must reflect exactly the successful commits.
func exerciseDirectoryLoad(t *testing.T, f *fixture, scope domain.Scope, count int, duration time.Duration) {
	t.Helper()
	const writers, readers = 8, 4
	ids, err := f.store.SyntheticSampleIDs(t.Context(), scope, int64(count), writers)
	if err != nil || len(ids) != writers {
		t.Fatal("sample selection")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	samples := make([][]time.Duration, writers+readers)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range samples {
		wg.Go(func() {
			write := i < writers
			interval := 100 * time.Millisecond
			if write {
				interval = 10 * time.Millisecond
			}
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for time.Since(start) < duration {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				before := time.Now()
				err := f.store.App(ctx, scope, write, func(tx ports.AppTx) error {
					if !write {
						report, e := application.Dashboard(tx, time.Now(), 90)
						if e != nil {
							return e
						}
						if report.Total != count || report.Flagged < 0 || report.Flagged > writers {
							return domain.ErrConflict
						}
						return nil
					}
					u, e := tx.User(ids[i], true)
					if e != nil {
						return e
					}
					if u.Risk != (len(samples[i])%2 == 1) {
						return domain.ErrConflict
					}
					u.Risk = !u.Risk
					return tx.PutUser(u)
				})
				if err != nil {
					t.Errorf("load worker %d failed: %T", i, err)
					cancel()
					return
				}
				samples[i] = append(samples[i], time.Since(before))
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	expected := 0
	for i, latencies := range samples {
		if len(latencies) == 0 {
			t.Fatal("idle worker")
		}
		if i < writers {
			expected += len(latencies) % 2
		}
	}
	err = f.store.App(ctx, scope, false, func(tx ports.AppTx) error {
		report, e := application.Dashboard(tx, time.Now(), 90)
		if e != nil {
			return e
		}
		if report.Flagged != expected || report.Total != count {
			return domain.ErrConflict
		}
		return nil
	})
	if err != nil {
		t.Fatal("final counters diverged")
	}
	t.Logf("directory load elapsed=%s writers=%d readers=%d", time.Since(start), writers, readers)
	logLoad(t, "write", samples[:writers])
	logLoad(t, "summary90d", samples[writers:])
}

func logLoad(t *testing.T, operation string, groups [][]time.Duration) {
	all := slices.Concat(groups...)
	slices.Sort(all)
	percentile := func(p int) time.Duration { return all[(p*len(all)-1)/100] }
	t.Logf("directory load %s count=%d p50=%s p95=%s p99=%s max=%s", operation, len(all), percentile(50), percentile(95), percentile(99), all[len(all)-1])
}
