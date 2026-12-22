package sqlstore

import (
	"context"
	"errors"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/google/uuid"
)

func TestDashboardBatchPreservesCallerLane(t *testing.T) {
	// No database is present: rejected callers must not open a transaction or
	// reach data readers while trying to bypass their per-App resource budget.
	store := &Store{}
	called := false
	err := store.ReadDashboardBatch(context.Background(), []string{uuid.NewString()}, func(ports.DashboardBatchTx) error {
		called = true
		return nil
	})
	if !errors.Is(err, domain.ErrUnavailable) || called {
		t.Fatal("ordinary scoped caller entered aggregate platform lane")
	}
	err = store.ReadDashboardBatch(resource.WithManagement(t.Context()), make([]string, ports.MaxDashboardApps+1), func(ports.DashboardBatchTx) error {
		called = true
		return nil
	})
	if !errors.Is(err, domain.ErrInvalid) || called {
		t.Fatal("unbounded batch reached the database")
	}
}

func TestDashboardBatchBoundsAndScope(t *testing.T) {
	id := uuid.NewString()
	window := ports.DashboardWindow{From: 86400, Since: 86400, To: 86400, At: 86401}
	if !dashboardWindowValid([]string{id}, window) {
		t.Fatal("valid report rejected")
	}
	for _, ids := range [][]string{nil, {id, id}, {"invalid"}, make([]string, ports.MaxDashboardApps+1)} {
		if dashboardWindowValid(ids, window) {
			t.Fatal("unbounded or noncanonical IDs accepted")
		}
	}
	for _, bad := range []ports.DashboardWindow{
		{From: 0, Since: 0, To: 90 * 86400, At: 90 * 86400},
		{From: 86400, Since: 0, To: 86400, At: 86401},
		{From: 86400, Since: 86400, To: 86400, At: 2 * 86400},
	} {
		if dashboardWindowValid([]string{id}, bad) {
			t.Fatal("unbounded window accepted")
		}
	}
	bound := &dashboardBatchTx{platform: &platformTx{&tx{}}, ids: []string{id}}
	if _, wide := any(bound).(ports.PlatformTx); wide {
		t.Fatal("dashboard must not expose platform transaction")
	}
	if _, err := bound.DashboardSummaries([]string{uuid.NewString()}, window); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("batch selected an App outside its reserved set")
	}
	bound.ids = nil
	if _, err := bound.DashboardSummaries([]string{id}, window); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("authority-only transaction read App data")
	}
}
