package sqlstore

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

// bucket=0 is reserved for current account state. Calendar buckets begin
// at midnight UTC+8. Sharding keeps unrelated logins off one hot counter.
func bucket(at time.Time) int64 { return (at.Unix()+28800)/86400*86400 - 28800 }

func (t *tx) projectAccount(u domain.User, create bool) error {
	changes := counterChanges{}
	var old string
	var until int64
	var mfa, risk, appeal bool
	hasMFA, hasAppeal := u.TOTPSecret != "", u.Appeal != ""
	if create {
		if err := t.exec("INSERT INTO ops_accounts(app_id,user_id,status,created_at,mfa,risk,appeal,ban_until,last_login) VALUES(?,?,?,?,?,?,?,?,0)", t.app, u.ID, u.Status, u.CreatedAt.Unix(), hasMFA, u.Risk, hasAppeal, u.BanUntil); err != nil {
			return err
		}
		ch := u.Channel
		if !slices.Contains([]string{"email", "phone", "other"}, ch) {
			ch = "unknown"
		}
		changes.add(u.ID, 0, ch, 1)
		changes.add(u.ID, 0, "total", 1)
		changes.add(u.ID, bucket(u.CreatedAt), "new", 1)
	} else {
		if err := t.one("SELECT status,mfa,risk,appeal,ban_until FROM ops_accounts WHERE app_id=? AND user_id=? FOR UPDATE", t.app, u.ID).Scan(&old, &mfa, &risk, &appeal, &until); err != nil {
			return classify(err)
		}
		if until == u.BanUntil && old == u.Status && mfa == hasMFA && risk == u.Risk && appeal == hasAppeal {
			return nil
		}
		if err := t.exec("UPDATE ops_accounts SET status=?,mfa=?,risk=?,appeal=?,ban_until=? WHERE app_id=? AND user_id=?", u.Status, hasMFA, u.Risk, hasAppeal, u.BanUntil, t.app, u.ID); err != nil {
			return err
		}
	}
	for _, d := range []struct {
		key           string
		before, after bool
	}{
		{"active", old == "active", u.Status == "active"}, {"disabled", old == "disabled", u.Status == "disabled"},
		{"mfa", old == "active" && mfa, u.Status == "active" && hasMFA}, {"flagged", risk, u.Risk}, {"appeals", appeal, hasAppeal},
	} {
		changes.add(u.ID, 0, d.key, boolInt(d.after)-boolInt(d.before))
	}
	return t.applyCounts(changes)
}

const (
	otherEvent = iota
	loginEvent
	failureEvent
	exitEvent
	moderationEvent
)

func eventKind(action string) int {
	switch action {
	case "session.create":
		return loginEvent
	case "login.password_failed":
		return failureEvent
	case "session.logout", "session.logout_all", "session.revoke", "session.limit", "user.signout":
		return exitEvent
	case "user.enable", "user.disable", "user.appeal", "user.reject_appeal":
		return moderationEvent
	}
	return otherEvent
}

// A single audit can be visible to the actor, subject and related user.
// Each distinct identity gets one opaque lookup key, never the raw identifier.
func (t *tx) eventKeys(a domain.Audit) []string {
	ids := [...]string{a.ActorID, a.SubjectID, a.RelatedUser}
	keys := make([]string, 0, len(ids))
	for i, id := range ids {
		if id != "" && len(id) <= 36 && !slices.Contains(ids[:i], id) {
			keys = append(keys, t.eventKey(id))
		}
	}
	return keys
}

func (t *tx) projectEvent(a domain.Audit) error {
	if t.app == "" {
		return nil
	}
	keys := t.eventKeys(a)
	if len(keys) > 0 {
		args := make([]any, 0, 5*len(keys))
		for _, key := range keys {
			args = append(args, t.app, key, a.CreatedAt.Unix(), a.ID, eventKind(a.Action))
		}
		values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?),", len(keys)), ",")
		if err := t.exec("INSERT INTO ops_events(app_id,user_id,created_at,event_id,kind) VALUES "+values, args...); err != nil {
			return err
		}
	}
	return t.recordActivity(a)
}

func (t *tx) recordActivity(a domain.Audit) error {
	var metric string
	switch a.Action {
	case "session.create":
		metric = "logins"
	case "login.password_ok":
		metric = "verified"
	case "login.password_failed":
		metric = "failed"
	default:
		return nil
	}
	day := bucket(a.CreatedAt)
	id := a.ActorID
	changes := counterChanges{}
	changes.add(id, day, metric, 1)
	if id == "" || metric == "verified" {
		return t.applyCounts(changes)
	}
	if metric == "logins" {
		var prev int64
		err := t.one("SELECT last_login FROM ops_accounts WHERE app_id=? AND user_id=? FOR UPDATE", t.app, id).Scan(&prev)
		if err != nil {
			return classify(err)
		}
		if prev < a.CreatedAt.Unix() {
			if err = t.exec("UPDATE ops_accounts SET last_login=? WHERE app_id=? AND user_id=?", a.CreatedAt.Unix(), t.app, id); err != nil {
				return err
			}
			// A histogram of each account's most recent login gives exact rolling
			// unique counts by summing disjoint days, never summing daily uniques.
			if prev == 0 || bucket(time.Unix(prev, 0)) != day {
				if prev > 0 {
					changes.add(id, bucket(time.Unix(prev, 0)), "latest", -1)
				}
				changes.add(id, day, "latest", 1)
			}
		}
	}
	l, f := boolInt(metric == "logins"), boolInt(metric == "failed")
	if err := t.exec("INSERT INTO ops_activity(app_id,bucket,user_id,logins,failures) VALUES(?,?,?,?,?) ON DUPLICATE KEY UPDATE logins=logins+?,failures=failures+?", t.app, day, id, l, f, l, f); err != nil {
		return err
	}
	var logins, failures int
	if err := t.one("SELECT logins,failures FROM ops_activity WHERE app_id=? AND bucket=? AND user_id=? FOR UPDATE", t.app, day, id).Scan(&logins, &failures); err != nil {
		return classify(err)
	}
	if l == 1 && logins == 1 {
		changes.add(id, day, "unique", 1)
	}
	if f == 1 && failures == 5 {
		changes.add(id, day, "alerts", 1)
	}
	return t.applyCounts(changes)
}

// Run only under the migration lock with all writers stopped. No key material
// or plaintext is persisted in the derived tables. A failed batch leaves the
// schema dirty; restore the pre-upgrade backup rather than replaying deltas.
func (s *Store) backfillOperations(ctx context.Context, c *sql.Conn, migration string) error {
	kinds := []string{"user", "audit"}
	switch migration {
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
					if kind == "work" {
						err = t.backfillWorkKey(id, r.payload)
					} else if kind == "user" {
						var u domain.User
						if err = t.open(kind, r.payload, &u); err == nil {
							if u.ID != id || u.AppID != app {
								err = domain.ErrUnavailable
							} else {
								err = t.projectAccount(u, true)
							}
						}
					} else {
						var a domain.Audit
						if err = t.open(kind, r.payload, &a); err == nil {
							if a.ID != id || a.AppID != app {
								err = domain.ErrUnavailable
							} else {
								if migration == "004_governance.sql" {
									err = t.indexAudit(a)
								} else {
									err = t.projectEvent(a)
								}
							}
						}
					}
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

func (t *tx) eventKey(user string) string {
	return t.store.vault.Digest(t.app+":ops-event", user)[:36]
}
func (t *tx) UserEvents(user, kind string, since, before int64, id string, limit int) ([]domain.Audit, error) {
	if user == "" || limit < 1 || limit > 101 {
		return nil, domain.ErrInvalid
	}
	var filters []int
	switch kind {
	case "auth":
		filters = []int{loginEvent, failureEvent, exitEvent}
	case "success":
		filters = []int{loginEvent}
	case "failed":
		filters = []int{failureEvent}
	case "exit":
		filters = []int{exitEvent}
	case "moderation":
		filters = []int{moderationEvent}
	case "all":
		filters = []int{0}
	default:
		return nil, domain.ErrInvalid
	}
	// Separate equality ranges avoid a filesort over the entire history when
	// the requested category spans multiple kinds. Merge at most 3 small pages.
	out := []domain.Audit{}
	for _, k := range filters {
		q := "SELECT e.event_id,e.created_at,e.kind,a.created_at,a.payload FROM ops_events e STRAIGHT_JOIN audit_events a ON a.app_id=e.app_id AND a.id=e.event_id WHERE e.app_id=? AND e.user_id=? AND e.created_at>=?"
		args := []any{t.app, t.eventKey(user), since}
		if k != 0 {
			q += " AND e.kind=?"
			args = append(args, k)
		}
		if id != "" {
			q += " AND (e.created_at<? OR (e.created_at=? AND e.event_id<?))"
			args = append(args, before, before, id)
		}
		q += " ORDER BY e.created_at DESC,e.event_id DESC LIMIT ?"
		rows, err := t.rows(q, append(args, limit)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var data []byte
			var event string
			var indexedAt, storedAt int64
			var indexedKind int
			if err = rows.Scan(&event, &indexedAt, &indexedKind, &storedAt, &data); err != nil {
				rows.Close()
				return nil, classify(err)
			}
			a, err := t.decodeUserEvent(data, user, event, indexedAt, storedAt, indexedKind)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, a)
		}
		if err = rows.Err(); err != nil {
			return nil, classify(err)
		}
	}
	slices.SortFunc(out, func(a, b domain.Audit) int {
		if a.CreatedAt.Unix() != b.CreatedAt.Unix() {
			return b.CreatedAt.Compare(a.CreatedAt)
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out[:min(limit, len(out))], nil
}

// The timeline cursor is built from the decrypted audit row. Do not paginate
// with a timestamp or event ID that differs from the index used by MySQL.
func (t *tx) decodeUserEvent(data []byte, user, event string, indexedAt, storedAt int64, kind int) (domain.Audit, error) {
	var a domain.Audit
	if err := t.open("audit", data, &a); err != nil {
		return domain.Audit{}, err
	}
	if a.AppID != t.app || a.ID != event || a.CreatedAt.Unix() != indexedAt || storedAt != indexedAt ||
		eventKind(a.Action) != kind || (a.ActorID != user && a.SubjectID != user && a.RelatedUser != user) {
		return domain.Audit{}, domain.ErrUnavailable
	}
	return a, nil
}

func (t *tx) UserSignals(id string, today int64) (last int64, failures int, err error) {
	err = t.one("SELECT a.last_login,COALESCE(d.failures,0) FROM ops_accounts a LEFT JOIN ops_activity d ON d.app_id=a.app_id AND d.user_id=a.user_id AND d.bucket=? WHERE a.app_id=? AND a.user_id=?", today, t.app, id).Scan(&last, &failures)
	return last, failures, classify(err)
}
func (t *tx) Counters(from, to int64) (map[int64]map[string]int, error) {
	rows, err := t.rows("SELECT bucket,metric,SUM(amount) FROM ops_counts WHERE app_id=? AND (bucket=0 OR bucket BETWEEN ? AND ?) GROUP BY bucket,metric", t.app, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[string]int{}
	for rows.Next() {
		var day int64
		var metric string
		var n int
		if err = rows.Scan(&day, &metric, &n); err != nil {
			return nil, classify(err)
		}
		if out[day] == nil {
			out[day] = map[string]int{}
		}
		out[day][metric] = n
	}
	return out, classify(rows.Err())
}
