package integration

import (
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/ports"
)

// Use only the disposable MySQL fixture. Seed expired and live rows side by
// side so a missing cutoff or batch bound fails even if the count looks right.
func TestBoundedMaintenance(t *testing.T) {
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
