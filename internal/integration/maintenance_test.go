package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Use only the disposable MySQL fixture. Seed expired and live rows side by
// side so a missing cutoff or batch bound fails even if the count looks right.
func TestBoundedMaintenance(t *testing.T) {
	t.Run("session-history", checkHistoryRetention)
	f, db := disposableMySQLFixture(t)
	ctx := t.Context()
	now := time.Now().Unix()
	actor, err := f.service.Platform().Operator(ctx, f.operatorToken, false)
	if err != nil {
		t.Fatal("synthetic operator")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO platform_idempotency(operator_id,idem_key,fingerprint,expires_at,payload)
 VALUES (?,'cleanup-old','test',1,'fixture'),(?,'cleanup-current','test',?,'fixture')`, actor.ID, actor.ID, now+3600); err != nil {
		t.Fatal("seed platform keys")
	}
	for _, stamp := range []int64{1, 2, now + 3600} {
		_, err := db.ExecContext(ctx, "INSERT INTO ops_activity(app_id,bucket,user_id,failures,logins) VALUES(?,?,?,0,1)", f.app1.ID, stamp, f.user1.ID)
		if err != nil {
			t.Fatal("seed activity")
		}
		_, err = db.ExecContext(ctx, "INSERT INTO operation_work(app_id,id,kind,state,revision,expires_at,payload,maker_key,served_at_us) VALUES(?,UUID(),'export','completed',1,?,'fixture','',0)", f.app1.ID, stamp)
		if err != nil {
			t.Fatal("seed work")
		}
	}
	for round, want := range []int{2, 1, 1} {
		removed, err := f.store.Cleanup(ctx, 1, 0)
		if err != nil || round < 2 && removed < 2 {
			t.Fatalf("round %d: removed=%d error=%T", round, removed, err)
		}
		for _, table := range []string{"ops_activity", "operation_work"} {
			var n int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE app_id=?", f.app1.ID).Scan(&n); err != nil || n != want {
				t.Fatalf("%s: remaining=%d want=%d", table, n, want)
			}
		}
	}
	var keys int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM platform_idempotency WHERE operator_id=? AND idem_key IN ('cleanup-old','cleanup-current')", actor.ID).Scan(&keys); err != nil || keys != 1 {
		t.Fatal("wrong platform retention")
	}
	if err := f.store.App(ctx, f.scope1, true, func(tx ports.AppTx) error {
		u, err := tx.User(f.user1.ID, true)
		if err != nil {
			return err
		}
		if err = u.ChangeBan(true, now, u.Epoch); err != nil {
			return err
		}
		return tx.PutUser(u)
	}); err != nil {
		t.Fatal("seed timed ban")
	}
	if err := f.store.App(ctx, f.scope1, false, func(tx ports.AppTx) error {
		rows, err := tx.ExpiringBans(0, "", now, 1)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].ID != f.user1.ID || rows[0].BanUntil != now || rows[0].Epoch != f.user1.Epoch+1 {
			t.Fatal("wrong expiry checkpoint")
		}
		next, err := tx.ExpiringBans(now, rows[0].ID, now, 1)
		if len(next) != 0 {
			t.Fatal("expiry repeated")
		}
		return err
	}); err != nil {
		t.Fatal("expiry query")
	}
}

// Keep a live control among expired records. Traverse equal-second login events
// across pages before and after bounded cleanup removes the credentials.
func checkHistoryRetention(t *testing.T) {
	f, db := disposableMySQLFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	const expired = 256
	err := f.store.App(ctx, f.scope1, true, func(tx ports.AppTx) error {
		for i := 0; i <= expired; i++ {
			id := fmt.Sprintf("history-%06d", i)
			expiry := now.Add(-48 * time.Hour)
			if i == expired {
				expiry = now.Add(time.Hour)
			}
			s := domain.Session{ID: id, UserID: f.user1.ID, Status: "active", Epoch: f.user1.Epoch, HandleDigest: id, ExpiresAt: expiry}
			if err := tx.PutSession(s); err != nil {
				return err
			}
			if err := tx.CreateToken(domain.Token{ID: id, ClientID: f.client.ClientID, UserID: s.UserID, Subject: s.UserID, SessionID: id, Expires: expiry.Unix()}); err != nil {
				return err
			}
			if err := tx.Audit(domain.Audit{ID: id, AppID: f.app1.ID, Action: "session.create", ActorID: s.UserID, RelatedUser: s.UserID, SubjectID: id, CreatedAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed history: %T", err)
	}
	verify := func(devices int) {
		t.Helper()
		err := f.store.App(ctx, f.scope1, false, func(tx ports.AppTx) error {
			var cursor string
			count := 0
			for {
				rows, err := tx.DeviceSessions(f.user1.ID, cursor, 31)
				if err != nil {
					return err
				}
				for _, s := range rows {
					if s.UserID != f.user1.ID || s.ID != fmt.Sprintf("history-%06d", expired-count) {
						return domain.ErrConflict
					}
					cursor = s.ID
					count++
				}
				if len(rows) < 31 {
					break
				}
			}
			if count != devices {
				return domain.ErrConflict
			}
			cursor = ""
			count = 0
			var before int64
			for {
				events, err := tx.UserEvents(f.user1.ID, "success", now.Unix(), before, cursor, 31)
				if err != nil {
					return err
				}
				for _, a := range events {
					if a.ID != fmt.Sprintf("history-%06d", expired-count) {
						return domain.ErrConflict
					}
					cursor, before = a.ID, a.CreatedAt.Unix()
					count++
				}
				if len(events) < 31 {
					break
				}
			}
			if count != expired+1 {
				return domain.ErrConflict
			}
			return nil
		})
		if err != nil {
			t.Fatalf("history mismatch with %d devices: %T", devices, err)
		}
	}
	verify(expired + 1)
	for remaining := expired; remaining > 0; remaining -= 32 {
		if _, err := f.store.Cleanup(ctx, 32, 0); err != nil {
			t.Fatalf("cleanup: %T", err)
		}
		for _, table := range []string{"sessions", "access_tokens"} {
			var n int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE app_id=? AND id LIKE 'history-%'", f.app1.ID).Scan(&n); err != nil || n != remaining-32+1 {
				t.Fatalf("unexpected %s remaining=%d", table, n)
			}
		}
	}
	verify(1)
}
