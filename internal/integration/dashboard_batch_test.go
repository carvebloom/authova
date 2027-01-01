package integration

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
)

// A large seed must never run merely because a developer has an existing DSN.
// Check ownership before setupTransport can insert even a fixture account.
func requireDirectoryCampaign(t *testing.T) {
	t.Helper()
	scale := os.Getenv("AUTHOVA_TEST_DIRECTORY_SCALE")
	load := os.Getenv("AUTHOVA_TEST_DIRECTORY_LOAD")
	if scale == "" && load == "" {
		return
	}
	if (scale != "100000" && scale != "1000000" && scale != "10000000") || (load != "" && load != "120s") {
		t.Fatal("unsupported directory campaign")
	}
	name := os.Getenv("AUTHOVA_TEST_DISPOSABLE_DATABASE")
	if !strings.HasPrefix(name, "authova_quality_") || strings.HasSuffix(name, "_restored") || !isOwnedRecoveryDatabase("mysql", os.Getenv("AUTHOVA_TEST_MYSQL_DSN"), name) {
		t.Fatal("directory load requires a matching owned disposable MySQL database")
	}
}

func TestDashboardBatch(t *testing.T) {
	requireDirectoryCampaign(t)
	organizationDatabases(t, func(t *testing.T, f *fixture) {
		get := func(ids, token string, want int) map[string]application.Report {
			t.Helper()
			r, err := http.NewRequest(http.MethodGet, f.server.URL+"/api/v1/apps/dashboard/summary?days=7&ids="+ids, nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Authorization", "Bearer "+token)
			resp, err := f.http.Do(r)
			if err != nil {
				t.Fatal("dashboard request")
			}
			defer resp.Body.Close()
			if resp.StatusCode != want {
				t.Fatalf("batch status %d want %d", resp.StatusCode, want)
			}
			var rows map[string]application.Report
			if want == 200 && (resp.Header.Get("Cache-Control") != "no-store" || json.NewDecoder(resp.Body).Decode(&rows) != nil) {
				t.Fatal("batch response")
			}
			return rows
		}
		// More than the per-App limit, with distinct actions, catches a global
		// LIMIT or a missing App partition in the aggregate SQL.
		for _, app := range []domain.App{f.app1, f.app2} {
			scope, _ := domain.AppScope(app.ID)
			if err := f.store.App(t.Context(), scope, true, func(tx ports.AppTx) error {
				for i := 0; i < 8; i++ {
					if err := tx.Audit(domain.Audit{ID: application.ID(), AppID: app.ID, Action: "batch." + app.ID, CreatedAt: time.Now().Add(time.Minute + time.Duration(i)*time.Second)}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal("seed bounded dashboard events")
			}
		}
		ids := f.app1.ID + "," + f.app2.ID
		rows := get(ids, f.operatorToken, 200)
		if len(rows) != 2 || rows[f.app1.ID].Total != 1 || rows[f.app2.ID].Total != 1 {
			t.Fatal("cross-app totals")
		}
		for _, app := range []domain.App{f.app1, f.app2} {
			if len(rows[app.ID].Recent) != 6 {
				t.Fatal("recent events must be bounded per App")
			}
			for _, event := range rows[app.ID].Recent {
				if !strings.HasSuffix(event.Action, app.ID) {
					t.Fatal("cross-App recent events")
				}
			}
		}
		if rows := get(ids+","+application.ID(), f.operatorToken, 200); len(rows) != 2 {
			t.Fatal("missing App must not discard healthy reports")
		}
		get(f.app1.ID+","+f.app1.ID, f.operatorToken, 400)
		get(ids, f.managementToken(), 403)
		checkDashboardBudget(t, f)
		checkConcurrentActivity(t, f)
	})
}

func TestSyntheticDirectoryProjection(t *testing.T) {
	requireDirectoryCampaign(t)
	mixed := os.Getenv("AUTHOVA_TEST_DIRECTORY_MIXED")
	if mixed != "" && (mixed != "1" || os.Getenv("AUTHOVA_TEST_DIRECTORY_LOAD") != "120s") {
		t.Fatal("invalid mixed campaign")
	}
	if mixed == "1" {
		t.Run("mysql", func(t *testing.T) {
			f := setupWithLoginBudget(t, "mysql", os.Getenv("AUTHOVA_TEST_MYSQL_DSN"), true, false, "", 5)
			directoryCampaign(t, f, true)
		})
		return
	}
	organizationDatabases(t, func(t *testing.T, f *fixture) { directoryCampaign(t, f, false) })
}
func directoryCampaign(t *testing.T, f *fixture, mixed bool) {
	sizes := []int{501}
	switch os.Getenv("AUTHOVA_TEST_DIRECTORY_SCALE") {
	case "100000":
		sizes = []int{100000}
	case "1000000":
		sizes = []int{1000000}
	case "10000000":
		sizes = []int{1000000, 10000000}
	}
	load := os.Getenv("AUTHOVA_TEST_DIRECTORY_LOAD")
	ctx := t.Context()
	app, e := f.service.CreateApp(ctx, f.operatorToken, "Synthetic directory", "bench-"+application.ID())
	if e != nil {
		t.Fatal("create capacity app")
	}
	scope, _ := domain.AppScope(app.ID)
	for i, count := range sizes {
		start := time.Now()
		if i == 0 {
			if _, err := f.store.LoadSyntheticUsers(ctx, scope, 500, f.user1.PasswordHash, nil); err != nil {
				t.Fatalf("initial seed %T", err)
			}
		}
		progress := func(n int) {
			if n%1000000 == 0 {
				t.Logf("committed users=%d", n)
			}
		}
		if _, err := f.store.LoadSyntheticUsers(ctx, scope, count, f.user1.PasswordHash, progress); err != nil {
			t.Fatalf("seed %T", err)
		}
		t.Logf("capacity users=%d seed=%s", count, time.Since(start))
		checkDirectoryPopulation(t, f, scope, count)
	}
	if mixed {
		mixedDirectory(t, f, app, scope, sizes[len(sizes)-1], 120*time.Second)
	} else if load == "120s" {
		exerciseDirectoryLoad(t, f, scope, sizes[len(sizes)-1], 120*time.Second)
	}
}

func checkDirectoryPopulation(t *testing.T, f *fixture, scope domain.Scope, count int) {
	t.Helper()
	ctx := t.Context()
	var e error
	start := time.Now()
	var after string
	var stamp int64
	var total int
	for {
		var users []ports.DirectoryEntry
		pageStart := time.Now()
		e = f.store.App(ctx, scope, false, func(tx ports.AppTx) error {
			var err error
			users, err = tx.Directory(ports.DirectoryFilter{Limit: 100, Before: stamp, ID: after})
			return err
		})
		if e != nil {
			t.Fatal("directory")
		}
		midpoint := (count / 200) * 100
		if total == 0 || total == midpoint || total == (count-1)/100*100 {
			t.Logf("directory offset=%d rows=%d elapsed=%s", total, len(users), time.Since(pageStart))
		}
		if total == midpoint && len(users) == 100 {
			checkDeepDirectoryPage(t, f, scope, stamp, after, users)
		}
		for _, u := range users {
			if u.AppID != scope.ID() || (after != "" && (stamp < u.CreatedAt.Unix() || stamp == u.CreatedAt.Unix() && after <= u.ID)) {
				t.Fatal("cursor order")
			}
			after, stamp = u.ID, u.CreatedAt.Unix()
			total++
		}
		if len(users) < 100 {
			break
		}
	}
	if total != count {
		t.Fatalf("expected %d got %d", count, total)
	}
	t.Logf("capacity traversed=%d elapsed=%s", total, time.Since(start))
	start = time.Now()
	e = f.store.App(ctx, scope, false, func(tx ports.AppTx) error {
		report, err := application.Dashboard(tx, time.Now(), 90)
		if err != nil {
			return err
		}
		var added int
		for _, day := range report.Days {
			added += day.New
		}
		if report.Total != count || report.Active != count || report.Channels["email"] != count || added != count {
			return domain.ErrConflict
		}
		return nil
	})
	if e != nil {
		t.Fatal("summary mismatch")
	}
	t.Logf("capacity summary90d=%s", time.Since(start))
}

// Synthetic accounts are all active and have no MFA, risk or appeal.
// Both directions must agree even when a page splits equal timestamps.
func checkDeepDirectoryPage(t *testing.T, f *fixture, scope domain.Scope, stamp int64, after string, want []ports.DirectoryEntry) {
	t.Helper()
	err := f.store.App(t.Context(), scope, false, func(tx ports.AppTx) error {
		for _, filter := range []string{"active", "no_mfa", "mfa", "risk", "appeal", "disabled", "deleted", "quarantined"} {
			rows, err := tx.Directory(ports.DirectoryFilter{Filter: filter, Before: stamp, ID: after, Limit: 100})
			if err != nil {
				return err
			}
			if filter != "active" && filter != "no_mfa" {
				if len(rows) != 0 {
					return domain.ErrConflict
				}
				continue
			}
			if len(rows) != len(want) {
				return domain.ErrConflict
			}
			for i, u := range rows {
				if u.ID != want[i].ID {
					return domain.ErrConflict
				}
			}
		}
		// The ascending checkpoint excludes the last item. Include the previous
		// page boundary as the final row of the mirrored interval.
		last := want[len(want)-1]
		facts, err := tx.AccountFacts(last.ID, last.CreatedAt.Unix(), stamp+1, len(want))
		if err != nil {
			return err
		}
		if len(facts) != len(want) || facts[len(facts)-1].ID != after {
			return domain.ErrConflict
		}
		for i, u := range want[:len(want)-1] {
			if facts[len(facts)-2-i].ID != u.ID {
				return domain.ErrConflict
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("deep directory filters and report cursor: %v", err)
	}
}

// Compare both admission lanes on identical data and a fixed reporting day.
// Every extra App has both successful logins and expired or revoked sessions.
func checkDashboardBudget(t *testing.T, f *fixture) {
	ctx := t.Context()
	count := ports.MaxDashboardApps
	if os.Getenv("AUTHOVA_TEST_DIRECTORY_SCALE") != "" {
		count = 500
	}
	ids := []string{f.app1.ID, f.app2.ID}
	err := f.store.Platform(ctx, true, func(tx ports.PlatformTx) error {
		for len(ids) < count {
			a := f.app1
			a.ID = application.ID()
			a.Key = strings.ReplaceAll(a.ID, "-", "")
			a.Slug = "budget-" + a.Key
			a.Issuer = f.service.BaseURL + "/a/" + a.Key
			if err := tx.PutApp(a); err != nil {
				return err
			}
			ids = append(ids, a.ID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := f.service.Platform().Operator(ctx, f.operatorToken, false)
	if err != nil {
		t.Fatal(err)
	}
	svc := &application.Service{Store: f.store, Vault: f.service.Vault}
	now := time.Now()
	seedDashboardActivity(t, f, ids[2:], now)
	application.WithClock(func() time.Time { return now })(svc)
	var calls atomic.Int64
	previous := f.store.ObserveTransaction
	f.store.ObserveTransaction = func(bool, time.Duration, error) { calls.Add(1) }
	defer func() { f.store.ObserveTransaction = previous }()
	var scopedTime, batchTime time.Duration
	var scopedCount, batchCount int64
	for offset := 0; offset < count; offset += ports.MaxDashboardApps {
		chunk := ids[offset:min(offset+ports.MaxDashboardApps, count)]
		start := time.Now()
		want, err := svc.Reporting().DashboardBatch(ctx, f.operatorToken, actor, chunk, 7)
		scopedTime += time.Since(start)
		scopedCount += calls.Swap(0)
		if err != nil || len(want) != len(chunk) {
			t.Fatalf("scoped reports %d: %v", len(want), err)
		}
		start = time.Now()
		got, err := svc.Reporting().DashboardBatch(resource.WithManagement(ctx), f.operatorToken, actor, chunk, 7)
		batchTime += time.Since(start)
		n := calls.Swap(0)
		batchCount += n
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("batch differs at offset %d: %v", offset, err)
		}
		for i, id := range chunk {
			if offset+i < 2 {
				continue
			}
			row := got[id]
			if row.Total != 1 || row.Active != 1 || row.Sessions != activeDashboardSessions || row.WAU != 1 || row.MAU != 1 || row.DAU != 1 || row.Days[6].Logins != dashboardLogins || len(row.Recent) != ports.MaxDashboardEvents {
				t.Fatalf("inconsistent reports for sample %d", offset+i)
			}
		}
		if n != 2 {
			t.Fatalf("dashboard transactions %d, want snapshot + recheck", n)
		}
	}
	t.Logf("dashboard comparison apps=%d scoped=%d (%s) batch=%d (%s)", count, scopedCount, scopedTime, batchCount, batchTime)
}

const (
	dashboardLogins         = 8
	activeDashboardSessions = dashboardLogins - 2
)

// Use the production projection writers, including encryption, rather than
// inserting counters. Tied event timestamps also exercise the ID tie-breaker.
func seedDashboardActivity(t *testing.T, f *fixture, apps []string, now time.Time) {
	t.Helper()
	start := time.Now()
	for _, id := range apps {
		scope, err := domain.AppScope(id)
		if err != nil {
			t.Fatal(err)
		}
		err = f.store.App(t.Context(), scope, true, func(tx ports.AppTx) error {
			user := domain.User{ID: application.ID(), AppID: id, Status: "active", Epoch: 1, CreatedAt: now, DisplayName: "Dashboard sample"}
			if err := tx.CreateUser(user, "", ""); err != nil {
				return err
			}
			for i := range dashboardLogins {
				session := domain.Session{ID: application.ID(), UserID: user.ID, Epoch: 1, Status: "active", CreatedAt: now, ExpiresAt: now.Add(time.Hour), HandleDigest: f.service.Digest(id, "session", application.ID())}
				switch i {
				case 0:
					session.ExpiresAt = now
				case 1:
					session.Status = "revoked"
				}
				if err := tx.PutSession(session); err != nil {
					return err
				}
				if err := tx.Audit(domain.Audit{ID: application.ID(), AppID: id, ActorID: user.ID, SubjectID: session.ID, Action: "session.create", CreatedAt: now}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("seeded reports apps=%d sessions=%d login events=%d elapsed=%s", len(apps), len(apps)*dashboardLogins, len(apps)*dashboardLogins, time.Since(start))
}

// Exercise the same user-day row from independent transactions. The final
// login and failure counts must include all commits, but only one active user
// and one crossing of the five-failure alert threshold.
func checkConcurrentActivity(t *testing.T, f *fixture) {
	t.Helper()
	ctx := t.Context()
	app, err := f.service.CreateApp(ctx, f.operatorToken, "Concurrent projections", "events-"+application.ID())
	if err != nil {
		t.Fatal(err)
	}
	scope, err := domain.AppScope(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	user := domain.User{ID: application.ID(), AppID: app.ID, Status: "active", Epoch: 1, CreatedAt: now, DisplayName: "Concurrent sample"}
	if err = f.store.App(ctx, scope, true, func(tx ports.AppTx) error { return tx.CreateUser(user, "", "") }); err != nil {
		t.Fatal(err)
	}
	const writers = 8
	start := make(chan struct{})
	done := make(chan error, writers)
	for range writers {
		go func() {
			<-start
			done <- f.store.App(ctx, scope, true, func(tx ports.AppTx) error {
				for _, action := range []string{"session.create", "login.password_failed"} {
					if err := tx.Audit(domain.Audit{ID: application.ID(), AppID: app.ID, ActorID: user.ID, Action: action, CreatedAt: now}); err != nil {
						return err
					}
				}
				return nil
			})
		}()
	}
	close(start)
	for range writers {
		if err := <-done; err != nil {
			t.Errorf("projection writer: %v", err)
		}
	}
	if t.Failed() {
		return
	}
	var report application.Report
	err = f.store.App(ctx, scope, false, func(tx ports.AppTx) error {
		var e error
		report, e = application.Dashboard(tx, now, 7)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	today := report.Days[6]
	if today.Logins != writers || today.Failed != writers || report.Alerts != 1 || report.DAU != 1 || report.WAU != 1 || report.MAU != 1 {
		t.Fatal("concurrent writes lost events or double-counted the user or threshold")
	}
	t.Logf("concurrent projection writers=%d logins=%d failures=%d alerts=%d", writers, today.Logins, today.Failed, report.Alerts)
}
