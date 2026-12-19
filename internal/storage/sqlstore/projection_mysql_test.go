package sqlstore

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

func TestTransactionalProjections(t *testing.T) {
	s, _ := outboxFixture(t, "mysql")
	ctx := t.Context()
	if _, err := s.db.Exec("INSERT INTO apps(id,app_key,slug,name,status,config_version,created_at) VALUES('a','a','a','a','active',1,0)"); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.introspectionStatement(cancelled); err == nil {
		t.Fatal("cancelled prepare succeeded")
	}
	stmt, err := s.introspectionStatement(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := s.introspectionStatement(ctx); err != nil || again != stmt {
		t.Fatal("statement not reused")
	}
	at := time.Unix(1750000000, 0).UTC()
	next := at.Add(24 * time.Hour)
	err = s.transaction(ctx, "a", true, func(x *tx) error {
		if e := x.CreateUser(domain.User{ID: "u", AppID: "a", Status: "active", CreatedAt: at}, "email", "digest"); e != nil {
			return e
		}
		for i, when := range []time.Time{at, at, next, at} {
			if e := x.Audit(domain.Audit{ID: fmt.Sprint("login", i), AppID: "a", ActorID: "u", SubjectID: "s", RelatedUser: "u", Action: "session.create", CreatedAt: when}); e != nil {
				return e
			}
		}
		for i := range 6 {
			if e := x.Audit(domain.Audit{ID: fmt.Sprint("failure", i), AppID: "a", ActorID: "u", Action: "login.password_failed", CreatedAt: at}); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	aborted := errors.New("force rollback")
	err = s.transaction(ctx, "a", true, func(x *tx) error {
		if e := x.Audit(domain.Audit{ID: "rollback", AppID: "a", ActorID: "u", Action: "session.create", CreatedAt: next}); e != nil {
			return e
		}
		return aborted
	})
	if !errors.Is(err, aborted) {
		t.Fatal(err)
	}
	verifyDailyActivity(t, s, at, next)
	checkProjectionBackfill(t, s)
	verifyDailyActivity(t, s, at, next)
	for _, drift := range []struct {
		statement string
		check     func(*tx) error
		want      string
	}{
		{"UPDATE users SET status='disabled' WHERE app_id='a'", (*tx).checkAccounts, "account projection mismatch"},
		{"UPDATE ops_events SET kind=0 WHERE app_id='a' AND event_id='login0'", (*tx).checkAuditSearch, "user event index mismatch"},
		{"DELETE FROM ops_events WHERE app_id='a' AND event_id='login0' LIMIT 1", (*tx).checkAuditSearch, "user event index incomplete"},
		{"DELETE FROM ops_events WHERE app_id='a' AND event_id='login3'", (*tx).checkAuditSearch, "user event index incomplete"},
	} {
		err = s.transaction(ctx, "a", true, func(x *tx) error {
			if e := x.exec(drift.statement); e != nil {
				return e
			}
			if failure := drift.check(x); failure == nil || failure.Error() != drift.want {
				return fmt.Errorf("expected %s, got %v", drift.want, failure)
			}
			return aborted
		})
		if !errors.Is(err, aborted) {
			t.Fatal(err)
		}
	}
}

// Measure INSERT statements on this transaction's connection only. Updates,
// selects and the surrounding HTTP flow are outside this write budget.
func TestProjectionWriteBudget(t *testing.T) {
	s, _ := outboxFixture(t, "mysql")
	ctx := t.Context()
	if _, err := s.db.Exec("INSERT INTO apps(id,app_key,slug,name,status,config_version,created_at) VALUES('a','a','a','a','active',1,0)"); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	err := s.transaction(ctx, "a", true, func(x *tx) error {
		var label string
		var previous int
		count := func(action string, limit int) error {
			var n int
			if e := x.one("SHOW SESSION STATUS LIKE 'Com_insert'").Scan(&label, &n); e != nil {
				return e
			}
			if limit > 0 && (n <= previous || n-previous > limit) {
				return fmt.Errorf("%s: got %d INSERTs, expected 1..%d", action, n-previous, limit)
			}
			previous = n
			return nil
		}
		if err := count("baseline", 0); err != nil {
			return err
		}
		if err := x.CreateUser(domain.User{ID: "u", AppID: "a", Status: "active", CreatedAt: at}, "email", "digest"); err != nil {
			return err
		}
		if err := count("create user", 4); err != nil {
			return err
		}
		for _, step := range []struct {
			action string
			limit  int
		}{{"session.create", 5}, {"session.logout", 3}} {
			if err := x.Audit(domain.Audit{ID: step.action, AppID: "a", ActorID: "u", SubjectID: "s", Action: step.action, CreatedAt: at}); err != nil {
				return err
			}
			if err := count(step.action, step.limit); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func verifyDailyActivity(t *testing.T, s *Store, at, next time.Time) {
	t.Helper()
	ctx := t.Context()
	if err := s.VerifyOperations(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	err := s.transaction(ctx, "a", false, func(x *tx) error {
		counts, e := x.Counters(bucket(at), bucket(next))
		if e != nil {
			return e
		}
		first, last := counts[bucket(at)], counts[bucket(next)]
		if first["new"] != 1 || first["logins"] != 3 || first["unique"] != 1 || first["failed"] != 6 || first["alerts"] != 1 || first["latest"] != 0 || last["latest"] != 1 || last["unique"] != 1 || last["logins"] != 1 {
			return errors.New("activity counters drifted")
		}
		events, e := x.UserEvents("u", "all", 0, 0, "", 20)
		if e != nil {
			return e
		}
		if len(events) != 10 {
			return errors.New("duplicate or rolled back index entry")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Only this newly created schema has a complete synthetic history. A production
// database may already have purged audit rows and cannot use this reset.
func checkProjectionBackfill(t *testing.T, s *Store) {
	t.Helper()
	ctx := t.Context()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, table := range []string{"ops_events", "ops_activity", "ops_counts", "ops_accounts", "audit_search"} {
		if _, err := conn.ExecContext(ctx, "DELETE FROM "+table+" WHERE app_id='a'"); err != nil {
			t.Fatal(err)
		}
	}
	for _, migration := range []string{"003_operations.sql", "004_governance.sql"} {
		if err := s.backfillOperations(ctx, conn, migration); err != nil {
			t.Fatal(err)
		}
	}
}
