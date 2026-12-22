package sqlstore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/carvebloom/authova/internal/domain"
)

// Check every account before any v8 DDL. Stream one row at a time on the
// migration connection. Do not retain identifiers or plaintext in errors.
func (s *Store) verifyDirectorySource(ctx context.Context, c *sql.Conn) error {
	rows, err := c.QueryContext(ctx, "SELECT app_id,id,payload FROM users ORDER BY app_id,id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var app, id string
		var data []byte
		if err = rows.Scan(&app, &id, &data); err != nil {
			return err
		}
		t := &tx{store: s, app: app}
		var account domain.User
		if app == "" || id == "" || t.open("user", data, &account) != nil || account.ID != id || account.AppID != app {
			return errors.New("v8 preflight: unreadable or mismatched user payload")
		}
	}
	return rows.Err()
}

// Historical migrations run against their original tables.
// Run only under the migration lock with all writers stopped. No key material
// or plaintext is persisted in the derived tables. A failed batch leaves the
// schema dirty; restore the pre-upgrade backup rather than replaying deltas.
func (s *Store) backfillOperations(ctx context.Context, c *sql.Conn, migration string) error {
	kinds := []string{"user", "audit"}
	switch migration {
	case "008_realm_directory.sql":
		kinds = []string{"user"}
	case "004_governance.sql":
		kinds = []string{"audit"}
	case "005_work_queue.sql":
		kinds = []string{"work"}
	}
	for _, kind := range kinds {
		table := "users"
		if kind == "work" {
			table = "operation_work"
		}
		if kind == "audit" {
			table = "audit_events"
		}
		var app, id string
		for {
			b, err := c.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			type record struct {
				app, id string
				payload []byte
			}
			var batch []record
			err = func() error {
				rows, err := b.QueryContext(ctx, "SELECT app_id,id,payload FROM "+table+" WHERE app_id>? OR (app_id=? AND id>?) ORDER BY app_id,id LIMIT 250", app, app, id)
				if err != nil {
					return err
				}
				defer rows.Close()
				for rows.Next() {
					var r record
					if err = rows.Scan(&r.app, &r.id, &r.payload); err != nil {
						return err
					}
					batch = append(batch, r)
				}
				return rows.Err()
			}()
			if err == nil {
				for _, r := range batch {
					app, id = r.app, r.id
					if app == "" {
						continue
					}
					t := &tx{store: s, sql: b, ctx: ctx, app: app, write: true}
					err = t.backfillLegacyRow(migration, kind, id, r.payload)
					if err != nil {
						break
					}
				}
			}
			if err != nil {
				_ = b.Rollback()
				return err
			}
			if err = b.Commit(); err != nil {
				return err
			}
			if len(batch) < 250 {
				break
			}
		}
	}
	return nil
}

func (t *tx) backfillLegacyRow(migration, kind, id string, payload []byte) error {
	switch kind {
	case "work":
		return t.backfillWorkKey(id, payload)
	case "user":
		var u domain.User
		if err := t.open(kind, payload, &u); err != nil {
			return err
		}
		if u.ID != id || u.AppID != t.app {
			return domain.ErrUnavailable
		}
		if migration == "008_realm_directory.sql" {
			profile, err := t.sealDirectory(u)
			if err != nil {
				return err
			}
			return t.exec("UPDATE users SET directory_payload=? WHERE app_id=? AND id=?", profile, t.app, id)
		}
		if err := t.exec("INSERT INTO ops_accounts(app_id,user_id,status,created_at,mfa,risk,appeal,ban_until,last_login) VALUES(?,?,?,?,?,?,?,?,0)", t.app, id, u.Status, u.CreatedAt.Unix(), u.TOTPSecret != "", u.Risk, u.Appeal != "", u.BanUntil); err != nil {
			return err
		}
		return t.projectAccount(u, true)
	case "audit":
		var a domain.Audit
		if err := t.open(kind, payload, &a); err != nil {
			return err
		}
		if a.ID != id || a.AppID != t.app {
			return domain.ErrUnavailable
		}
		if migration == "004_governance.sql" {
			return t.exec("INSERT INTO audit_search(app_id,event_id,created_at,action_key,actor_key,subject_key) VALUES(?,?,?,?,?,?)", t.app, id, a.CreatedAt.Unix(), t.auditDigest("action", a.Action), t.auditDigest("actor", a.ActorID), t.auditDigest("subject", a.SubjectID))
		}
		return t.projectEvent(a, loginQueries{
			"SELECT last_login FROM ops_accounts WHERE app_id=? AND user_id=? FOR UPDATE",
			"UPDATE ops_accounts SET last_login=? WHERE app_id=? AND user_id=?",
		})
	default:
		return domain.ErrInvalid
	}
}

// Stop before the dirty marker or any v6 DDL if a legacy projection would
// silently lose a row. The deployment must quiesce all writers first.
func verifyFoldSource(ctx context.Context, c *sql.Conn) error {
	const drift = `SELECT EXISTS(SELECT 1 FROM owner_locks)
 OR EXISTS(SELECT 1 FROM users u LEFT JOIN ops_accounts p ON p.app_id=u.app_id AND p.user_id=u.id
 WHERE p.user_id IS NULL OR p.status<>u.status OR p.created_at<>u.created_at OR p.mfa NOT IN (0,1) OR p.appeal NOT IN (0,1) OR p.risk NOT IN (0,1))
 OR EXISTS(SELECT 1 FROM audit_events a LEFT JOIN audit_search s ON s.app_id=a.app_id AND s.event_id=a.id
 WHERE a.app_id<>'' AND (s.event_id IS NULL OR a.created_at<>s.created_at OR LENGTH(s.actor_key)<>36 OR LENGTH(s.subject_key)<>36 OR LENGTH(s.action_key)<>36))
 OR EXISTS(SELECT 1 FROM ops_accounts p LEFT JOIN users u ON u.app_id=p.app_id AND u.id=p.user_id WHERE u.id IS NULL)
 OR EXISTS(SELECT 1 FROM audit_search s LEFT JOIN audit_events a ON s.app_id=a.app_id AND s.event_id=a.id WHERE a.id IS NULL OR s.app_id='')`
	var unsafe bool
	if err := c.QueryRowContext(ctx, drift).Scan(&unsafe); err != nil {
		return err
	}
	if unsafe {
		return errors.New("v6 source mismatch: inspect owner locks and account/audit projections")
	}
	return nil
}
