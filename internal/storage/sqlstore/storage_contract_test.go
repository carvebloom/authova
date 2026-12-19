package sqlstore

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// Run the actual locking selectors against selective data. A structural
// index check alone misses cases where the optimizer chooses a tenant scan.
func TestStorageContract(t *testing.T) {
	s, _ := outboxFixture(t, "mysql")
	ctx := t.Context()
	exec := func(q string) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO apps(id,app_key,slug,name,status,config_version,created_at) VALUES('a','a','a','a','active',1,0)")
	exec("INSERT INTO users(app_id,id,status,session_epoch,created_at,payload) VALUES('a','u','active',1,0,'x')")
	exec("INSERT INTO operators(id,email_digest,status,role,payload) VALUES('o','digest','active','owner','x')")
	exec("INSERT INTO clients(app_id,id,client_id,status,payload) VALUES('a','c','c','active','x')")
	exec("INSERT INTO agents(app_id,id,client_id,status,config_version,payload) VALUES('a','g','c','active',1,'x')")
	exec("INSERT INTO sessions(app_id,id,user_id,handle_digest,status,session_epoch,expires_at,payload) VALUES('a','s','u','h','active',1,5000,'x')")
	exec("INSERT INTO access_tokens(app_id,id,client_id,user_id,session_id,expires_at,revoked,payload) VALUES('a','human','c','u','s',5000,0,'x'),('a','machine','c',NULL,NULL,5000,0,'x')")
	exec("INSERT INTO flows(app_id,id,client_id,expires_at,payload) VALUES('a','f','c',5000,'x')")
	exec("INSERT INTO outbox(app_id,id,available_at,attempts,completed,payload) VALUES('a','m',0,0,2,'x')")
	for _, invalid := range []string{
		"UPDATE access_tokens SET user_id=NULL WHERE id='human'",
		"UPDATE access_tokens SET session_id=NULL WHERE id='human'",
		"UPDATE access_tokens SET revoked=2 WHERE id='machine'",
		"UPDATE users SET status='bogus'", "UPDATE users SET mfa=2", "UPDATE users SET risk=-1",
		"UPDATE users SET ban_until=-1", "UPDATE users SET session_epoch=-1",
		"UPDATE clients SET kind='bogus'", "UPDATE clients SET status='bogus'",
		"UPDATE sessions SET status='bogus'", "UPDATE apps SET require_mfa=2", "UPDATE apps SET config_version=0", "UPDATE agents SET status='bogus'", "UPDATE operators SET status='bogus'",
		"UPDATE outbox SET completed=3", "UPDATE outbox SET outcome_unknown=2", "UPDATE outbox SET attempts=-1",
	} {
		_, err := s.db.ExecContext(ctx, invalid)
		var dbErr *mysql.MySQLError
		if !errors.As(err, &dbErr) || dbErr.Number != 3819 {
			t.Fatalf("expected MySQL CHECK rejection for %s, got %v", invalid, err)
		}
	}
	// Only the last row is expired. No scheduler or customer data involved.
	exec("CREATE TABLE sample_expiry (n INT PRIMARY KEY, expiry BIGINT NOT NULL)")
	exec("INSERT INTO sample_expiry WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<1000) SELECT n,IF(n=1000,1,5000) FROM seq")
	for _, q := range []string{
		"INSERT INTO codes(app_id,digest,flow_id,expires_at,used) SELECT 'a',n,'f',expiry,0",
		"INSERT INTO idempotency(app_id,idem_key,fingerprint,expires_at,payload) SELECT 'a',n,'fp',expiry,'x'",
		"INSERT INTO refresh_families(app_id,id,client_id,session_id,expires_at,revoked) SELECT 'a',n,'c','s',expiry,0",
		"INSERT INTO passkey_ceremonies(app_id,id,user_id,expires_at,payload) SELECT 'a',n,'u',expiry,'x'",
		"INSERT INTO agent_installations(app_id,id,agent_id,tenant_id,status,config_version,expires_at,payload) SELECT 'a',n,'g','tenant','active',1,expiry,'x'",
		"INSERT INTO management_sessions(digest,operator_id,expires_at,revoked,payload) SELECT n,'o',expiry,0,'x'",
		"INSERT INTO platform_idempotency(operator_id,idem_key,fingerprint,expires_at,payload) SELECT 'o',n,'fp',expiry,'x'",
	} {
		exec(q + " FROM sample_expiry")
	}
	check := func(table, query string, args ...any) {
		t.Helper()
		exec("ANALYZE TABLE " + table)
		var plan string
		if err := s.db.QueryRowContext(ctx, "EXPLAIN ANALYZE "+query, args...).Scan(&plan); err != nil {
			t.Fatal(err)
		}
		index := "idx_" + table + "_expiry"
		if !strings.Contains(plan, "using "+index+" ") || !strings.Contains(strings.SplitN(plan, "\n", 2)[0], "rows=1 loops=1") {
			t.Fatalf("expected selective expiry lookup on %s, got %s", table, plan)
		}
		t.Logf("%s returned one expired row", index)
	}
	seen := 0
	for _, item := range appExpiry {
		switch item.table {
		case "codes", "idempotency", "refresh_families", "passkey_ceremonies":
			check(item.table, purgeSelect(item.table, item.column, "app_id=? AND "+item.predicate), "a", 100, 10)
			seen++
		}
	}
	if seen != 4 {
		t.Fatal("expiry selection changed")
	}
	item := installationExpiry
	check(item.table, purgeSelect(item.table, item.column, item.predicate), "a", 100, 10)
	check("management_sessions", purgeSelect("management_sessions", "digest", "expires_at<?"), 100, 10)
	check("platform_idempotency", platformReceiptQuery, 100, 10)
}
