package sqlstore

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	catalog "github.com/carvebloom/authova/internal/migrations"
	"github.com/carvebloom/authova/internal/ports"
)

// Populate v1 before running the historical backfills. Both tenants have
// identical local IDs so an unscoped transfer cannot pass the readback.
func TestFoldIndexesUpgrade(t *testing.T) {
	s, _ := emptyMySQLFixture(t, "mysql")
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	c, e := s.db.Conn(ctx)
	must(e)
	defer c.Close()
	exec := func(q string, args ...any) { t.Helper(); _, err := c.ExecContext(ctx, q, args...); must(err) }
	_, _, e = migrationSource(ctx, c, 0)
	must(e)
	runner, e := catalog.NewExecutor(ctx, c, "mysql")
	must(e)
	names, e := catalog.Names("mysql")
	must(e)
	at := time.Unix(1750000000, 0).UTC()
	for i, name := range names[:5] {
		must(runner.Apply(ctx, name))
		if i == 0 {
			for n, app := range []string{"a", "b"} {
				actor := &tx{store: s, app: app}
				exec("INSERT INTO apps(id,app_key,slug,name,status,config_version,created_at) VALUES(?,?,?,?,'active',1,0)", app, app, app, app)
				user := domain.User{AppID: app, ID: "u", Status: "active", CreatedAt: at, Risk: n == 1, Channel: "email"}
				sealed, err := actor.seal("user", user)
				must(err)
				exec("INSERT INTO users(app_id,id,status,session_epoch,created_at,payload) VALUES(?,'u','active',0,?,?)", app, at.Unix(), sealed)
				when := at.Add(time.Duration(n) * time.Hour)
				sealed, err = actor.seal("audit", domain.Audit{ID: "login", AppID: app, ActorID: "u", SubjectID: "u", Action: "session.create", CreatedAt: when})
				must(err)
				exec("INSERT INTO audit_events(app_id,id,created_at,payload) VALUES(?,'login',?,?)", app, when.Unix(), sealed)
			}
			exec("INSERT INTO audit_events(app_id,id,created_at,payload) VALUES('','platform',0,?)", []byte{1})
		}
		if i >= 2 {
			must(s.backfillOperations(ctx, c, name))
		}
		data, err := catalog.Files.ReadFile("sql/mysql/" + name)
		must(err)
		sum := fmt.Sprintf("%x", sha256.Sum256(data))
		exec("INSERT INTO authova_migration_history(version,checksum) VALUES(?,?)", i+1, sum)
		exec("UPDATE authova_schema SET version=?,checksum=? WHERE singleton=1", i+1, sum)
	}
	if err := s.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "guarded migration") {
		t.Fatalf("unguarded upgrade: %v", err)
	}
	refuse := func() {
		t.Helper()
		if err := s.migrate(ctx, 5, 6); err == nil || !strings.Contains(err.Error(), "v6 source mismatch") {
			t.Fatalf("unexpected migration outcome: %v", err)
		}
		var v, d int
		must(c.QueryRowContext(ctx, "SELECT version,dirty FROM authova_schema WHERE singleton=1").Scan(&v, &d))
		if v != 5 || d != 0 {
			t.Fatal("refusal changed source")
		}
	}
	exec("INSERT INTO owner_locks VALUES('a')")
	refuse()
	exec("DELETE FROM owner_locks WHERE app_id='a'")
	exec("UPDATE ops_accounts SET status='disabled' WHERE app_id='a'")
	refuse()
	exec("UPDATE ops_accounts SET status='active' WHERE app_id='a'")
	exec("DELETE FROM audit_search WHERE app_id='a'")
	refuse()
	exec("DELETE FROM audit_search")
	must(s.backfillOperations(ctx, c, names[3]))
	must(s.migrate(ctx, 5, 6))
	exec("INSERT INTO outbox_dispatch(app_id,last_dispatch_at,next_dispatch_at) VALUES('a',1234567890123456,1234567890123457)")
	exec("UPDATE apps SET require_mfa=2 WHERE id='a'")
	if err := s.migrate(ctx, 6, 7); err == nil || !strings.Contains(err.Error(), "constraints on apps") {
		t.Fatalf("invalid flag accepted: %v", err)
	}
	var clean int
	must(c.QueryRowContext(ctx, "SELECT COUNT(*) FROM authova_schema WHERE version=6 AND dirty=0").Scan(&clean))
	if clean != 1 {
		t.Fatal("invalid flag changed migration state")
	}
	exec("UPDATE apps SET require_mfa=1 WHERE id='a'")
	must(s.migrate(ctx, 6, 7))
	var last, next int64
	must(c.QueryRowContext(ctx, "SELECT last_dispatch_at_us,next_dispatch_at_us FROM outbox_dispatch WHERE app_id='a'").Scan(&last, &next))
	if last != 1234567890123456 || next != 1234567890123457 {
		t.Fatal("dispatch precision changed")
	}
	// A revoked grant is still proof of ownership. The same client identifier
	// in an unrelated realm without any grants must remain unbound.
	for _, app := range []string{"a", "b"} {
		client := domain.Client{ID: "internal", ClientID: "shared", AppID: app, Status: "active", Kind: "public"}
		payload, err := (&tx{store: s, app: app}).seal("client", client)
		must(err)
		exec("INSERT INTO clients(id,app_id,client_id,status,payload) VALUES('internal',?,'shared','active',?)", app, payload)
	}
	exec("INSERT INTO organizations(id,app_id,slug,name,status,config_version) VALUES('org','a','group-a','Group A','active',1)")
	exec("INSERT INTO organization_members(app_id,id,organization_id,user_id,role,status,config_version) VALUES('a','member','org','u','owner','active',1)")
	exec("INSERT INTO organization_client_admissions(app_id,id,organization_id,member_id,client_id,status,config_version) VALUES('a','grant','org','member','shared','revoked',2)")
	var saved []byte
	must(c.QueryRowContext(ctx, "SELECT payload FROM users WHERE app_id='b' AND id='u'").Scan(&saved))
	exec("UPDATE users SET payload='invalid' WHERE app_id='b' AND id='u'")
	if e := s.MigrateFrom(ctx, 7, 8); e == nil || !strings.Contains(e.Error(), "v8 preflight") {
		t.Fatal("damaged source accepted or unexpected error", e)
	}
	must(c.QueryRowContext(ctx, "SELECT COUNT(*) FROM authova_schema WHERE version=7 AND dirty=0 AND NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='users' AND column_name='directory_payload')").Scan(&clean))
	if clean != 1 {
		t.Fatal("preflight changed source schema")
	}
	exec("UPDATE users SET payload=? WHERE app_id='b' AND id='u'", saved)
	must(s.MigrateFrom(ctx, 7, 8))
	var bindings int
	must(c.QueryRowContext(ctx, "SELECT COUNT(*) FROM clients WHERE client_id='shared' AND ((app_id='a' AND organization_id='org') OR (app_id='b' AND organization_id IS NULL))").Scan(&bindings))
	if bindings != 2 {
		t.Fatal("historical client binding lost or copied across realms")
	}
	if _, err := c.ExecContext(ctx, "UPDATE clients SET organization_id=NULL WHERE app_id='a' AND client_id='shared'"); err == nil {
		t.Fatal("detached a revoked admission")
	}
	must(s.Migrate(ctx))
	for n, app := range []string{"a", "b"} {
		must(s.VerifyOperations(ctx, app))
		must(s.transaction(ctx, app, false, func(x *tx) error {
			last, _, err := x.UserSignals("u", bucket(at))
			if err != nil {
				return err
			}
			if last != at.Unix()+int64(n)*3600 {
				return fmt.Errorf("last login mismatch for %s", app)
			}
			audits, err := x.SearchAudit(ports.AuditFilter{Actor: "u", Subject: "u", Action: "session.create"})
			if err != nil {
				return err
			}
			if len(audits) != 1 || audits[0].AppID != app {
				return fmt.Errorf("scoped search mismatch")
			}
			users, err := x.Directory(ports.DirectoryFilter{Filter: "risk", Limit: 10})
			if err != nil {
				return err
			}
			if len(users) != n {
				return fmt.Errorf("scoped directory mismatch")
			}
			return nil
		}))
	}
	// Directory reads must be independent of the credential envelope, but a
	// copied summary from the same user ID in another realm must fail closed.
	readDirectory := func(x *tx) error {
		rows, err := x.Directory(ports.DirectoryFilter{Limit: 10})
		if err == nil && len(rows) != 1 {
			t.Fatal("expected the projected account")
		}
		return err
	}
	exec("UPDATE users SET payload='invalid' WHERE app_id='b'")
	must(s.transaction(ctx, "b", false, readDirectory))
	if s.VerifyOperations(ctx, "b") == nil {
		t.Fatal("invalid account envelope accepted")
	}
	exec("UPDATE users b JOIN users a ON a.app_id='a' AND a.id=b.id SET b.directory_payload=a.directory_payload WHERE b.app_id='b'")
	if s.transaction(ctx, "b", false, readDirectory) == nil {
		t.Fatal("cross-realm directory envelope accepted")
	}
}
