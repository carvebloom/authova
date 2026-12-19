package integration

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func TestDashboardBatch(t *testing.T) {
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
		ids := f.app1.ID + "," + f.app2.ID
		rows := get(ids, f.operatorToken, 200)
		if len(rows) != 2 || rows[f.app1.ID].Total != 1 || rows[f.app2.ID].Total != 1 {
			t.Fatal("cross-app totals")
		}
		get(f.app1.ID+","+f.app1.ID, f.operatorToken, 400)
		get(ids, f.managementToken(), 403)
	})
}

func TestSyntheticDirectoryProjection(t *testing.T) {
	organizationDatabases(t, func(t *testing.T, f *fixture) {
		count := 501
		switch os.Getenv("AUTHOVA_TEST_DIRECTORY_SCALE") {
		case "":
		case "100000":
			count = 100000
		case "1000000":
			count = 1000000
		default:
			t.Fatal("unsupported synthetic directory scale")
		}
		load := os.Getenv("AUTHOVA_TEST_DIRECTORY_LOAD")
		if load != "" && (load != "120s" || count < 100000) {
			t.Fatal("load requires 120s and at least 100000 synthetic accounts")
		}
		ctx := t.Context()
		app, e := f.service.CreateApp(ctx, f.operatorToken, "Synthetic directory", "bench-"+application.ID())
		if e != nil {
			t.Fatal("create capacity app")
		}
		scope, _ := domain.AppScope(app.ID)
		start := time.Now()
		for _, n := range []int{500, count} {
			if _, err := f.store.LoadSyntheticUsers(ctx, scope, n, f.user1.PasswordHash, nil); err != nil {
				t.Fatalf("seed %T", err)
			}
		}
		t.Logf("capacity users=%d seed=%s", count, time.Since(start))
		start = time.Now()
		var after string
		var stamp int64
		var total int
		for {
			var users []domain.User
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
				if u.AppID != app.ID || (after != "" && (stamp < u.CreatedAt.Unix() || stamp == u.CreatedAt.Unix() && after <= u.ID)) {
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
		if load == "120s" {
			exerciseDirectoryLoad(t, f, scope, count, 120*time.Second)
		}
	})
}

// Synthetic accounts are all active and have no MFA, risk or appeal.
// Both directions must agree even when a page splits equal timestamps.
func checkDeepDirectoryPage(t *testing.T, f *fixture, scope domain.Scope, stamp int64, after string, want []domain.User) {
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
