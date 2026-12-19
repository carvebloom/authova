package sqlstore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

// Cleanup reclaims expired transient facts in bounded App transactions.
// User/identifier identities and retained issuer/key identities are never silently deleted.
func (s *Store) Cleanup(ctx context.Context, batch int, auditDays int) (removed int64, err error) {
	if batch < 1 || batch > 1000 {
		return 0, domain.ErrInvalid
	}
	now := s.now()
	// Reject retention periods that would wrap time.Duration and move
	// the deletion cutoff into the future.
	if auditDays < 0 || auditDays > int((1<<63-1)/(24*time.Hour)) {
		return 0, domain.ErrInvalid
	}
	cursor := ""
	for {
		var apps []domain.App
		err = s.transaction(ctx, "", false, func(t *tx) error {
			var e error
			apps, e = (&platformTx{t}).Apps(cursor, 100)
			return e
		})
		if err != nil {
			return removed, err
		}
		for _, app := range apps {
			n, e := s.cleanupScope(ctx, app.ID, batch, now, auditDays)
			if e != nil {
				return removed, e
			}
			removed += n
		}
		if len(apps) < 100 {
			break
		}
		cursor = apps[len(apps)-1].ID
	}
	n, e := s.cleanupScope(ctx, "", batch, now, auditDays)
	return removed + n, e
}

// Only a confirmed commit contributes to the returned count.
func (s *Store) cleanupScope(ctx context.Context, app string, batch int, now time.Time, auditDays int) (int64, error) {
	var count int64
	err := s.transaction(ctx, app, true, func(t *tx) error {
		cutoff := now.Add(-24 * time.Hour).Unix()
		var err error
		if app == "" {
			count, err = t.cleanupPlatform(batch, cutoff)
		} else {
			count, err = t.cleanupApp(batch, now, cutoff)
		}
		if err != nil || auditDays == 0 {
			return err
		}
		auditCutoff := now.Add(-time.Duration(auditDays) * 24 * time.Hour).Unix()
		if app != "" {
			n, e := t.cleanupAgents(batch, auditCutoff, now)
			if e != nil {
				return e
			}
			count += n
		}
		n, e := t.purge("audit_events", "id", "app_id=? AND created_at<?", batch, app, auditCutoff)
		count += n
		return e
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// Keep selection SQL shared with the MySQL execution-plan tests. Identifiers
// and predicates are fixed by the store and never come from requests.
type purgeSpec struct{ table, column, predicate string }

var appExpiry = []purgeSpec{
	{"access_tokens", "id", "expires_at<?"},
	{"refresh_tokens", "digest", "expires_at<?"},
	{"codes", "digest", "expires_at<?"},
	{"challenges", "id", "expires_at<?"},
	{"passkey_ceremonies", "id", "expires_at<?"},
	{"flows", "id", "expires_at<? AND NOT EXISTS(SELECT 1 FROM codes c WHERE c.app_id=flows.app_id AND c.flow_id=flows.id) AND NOT EXISTS(SELECT 1 FROM challenges c WHERE c.app_id=flows.app_id AND c.flow_id=flows.id)"},
	{"refresh_families", "id", "expires_at<? AND NOT EXISTS(SELECT 1 FROM access_tokens x WHERE x.app_id=refresh_families.app_id AND x.family_id=refresh_families.id) AND NOT EXISTS(SELECT 1 FROM refresh_tokens x WHERE x.app_id=refresh_families.app_id AND x.family_id=refresh_families.id)"},
	{"sessions", "id", "expires_at<? AND NOT EXISTS(SELECT 1 FROM access_tokens x WHERE x.app_id=sessions.app_id AND x.session_id=sessions.id) AND NOT EXISTS(SELECT 1 FROM refresh_families x WHERE x.app_id=sessions.app_id AND x.session_id=sessions.id)"},
	{"idempotency", "idem_key", "expires_at<?"},
}

var installationExpiry = purgeSpec{"agent_installations", "id", `app_id=? AND expires_at<? AND NOT EXISTS(SELECT 1 FROM agent_grants g WHERE g.app_id=agent_installations.app_id AND g.installation_id=agent_installations.id) AND NOT EXISTS(SELECT 1 FROM agent_tokens b WHERE b.app_id=agent_installations.app_id AND b.installation_id=agent_installations.id)`}

const platformReceiptQuery = "SELECT operator_id,idem_key FROM platform_idempotency WHERE expires_at<? LIMIT ? FOR UPDATE SKIP LOCKED"

func purgeSelect(table, column, predicate string) string {
	return fmt.Sprintf("SELECT %s FROM %s WHERE %s LIMIT ? FOR UPDATE SKIP LOCKED", column, table, predicate)
}

func (t *tx) cleanupApp(batch int, now time.Time, cutoff int64) (int64, error) {
	work, err := t.execCount("DELETE FROM operation_work WHERE app_id=? AND expires_at<=? ORDER BY expires_at,id LIMIT ?", t.app, now.Unix(), batch)
	if err != nil {
		return 0, err
	}
	activity, err := t.execCount("DELETE FROM ops_activity WHERE app_id=? AND bucket<? ORDER BY bucket,user_id LIMIT ?", t.app, bucket(now.AddDate(0, 0, -91)), batch)
	if err != nil {
		return 0, err
	}
	removed := work + activity

	for _, item := range appExpiry {
		n, e := t.purge(item.table, item.column, "app_id=? AND "+item.predicate, batch, t.app, cutoff)
		if e != nil {
			return 0, e
		}
		removed += n
	}
	return removed, nil
}

// Keep autonomous grants while their installation can still be renewed.
// Delete grants before installations and preserve all agent token references.
func (t *tx) cleanupAgents(batch int, agentCutoff int64, now time.Time) (int64, error) {
	var committed int64
	n, e := t.purge("agent_grants", "id", `app_id=? AND expires_at<? AND NOT EXISTS(SELECT 1 FROM agent_tokens b WHERE b.app_id=agent_grants.app_id AND b.grant_id=agent_grants.id) AND (user_id IS NOT NULL OR NOT EXISTS(SELECT 1 FROM agent_installations i WHERE i.app_id=agent_grants.app_id AND i.id=agent_grants.installation_id AND i.expires_at>?))`, batch, t.app, agentCutoff, now.Unix())
	if e != nil {
		return 0, e
	}
	committed += n
	n, e = t.purge(installationExpiry.table, installationExpiry.column, installationExpiry.predicate, batch, t.app, agentCutoff)
	if e != nil {
		return 0, e
	}
	committed += n

	return committed, nil
}

func (t *tx) cleanupPlatform(batch int, cutoff int64) (int64, error) {
	outbox, err := t.purge("outbox", "id", "completed<>0 AND available_at<?", batch, cutoff)
	if err != nil {
		return 0, err
	}
	sessions, err := t.purge("management_sessions", "digest", "expires_at<?", batch, cutoff)
	if err != nil {
		return 0, err
	}
	rows, err := t.rows(platformReceiptQuery, cutoff, batch)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	args := []any{cutoff}
	for rows.Next() {
		var operator, key string
		if err := rows.Scan(&operator, &key); err != nil {
			return 0, classify(err)
		}
		args = append(args, operator, key)
	}
	if err := rows.Err(); err != nil {
		return 0, classify(err)
	}
	if len(args) == 1 {
		return outbox + sessions, nil
	}
	tuples := strings.TrimSuffix(strings.Repeat("(?,?),", (len(args)-1)/2), ",")
	n, err := t.execCount("DELETE FROM platform_idempotency WHERE expires_at<? AND (operator_id,idem_key) IN ("+tuples+")", args...)
	return outbox + sessions + n, err
}

// All identifiers and predicates are private constants above. Lock a bounded
// set, then recheck its scope, expiry and references in one DELETE.
func (t *tx) purge(table, column, predicate string, batch int, args ...any) (int64, error) {
	query := purgeSelect(table, column, predicate)
	rows, err := t.rows(query, append(args, batch)...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	start := len(args)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return 0, classify(err)
		}
		args = append(args, id)
	}
	if err := rows.Err(); err != nil {
		return 0, classify(err)
	}
	if len(args) == start {
		return 0, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(args)-start), ",")
	return t.execCount(fmt.Sprintf("DELETE FROM %s WHERE %s AND %s IN (%s)", table, predicate, column, marks), args...)
}
