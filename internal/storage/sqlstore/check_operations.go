package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

// VerifyOperations is an explicit, time-bounded, read-only consistency check.
// Stream a single repeatable-read snapshot. Never repair totals based on a
// partial scan or recreate historical counters from retained events.
func (s *Store) VerifyOperations(ctx context.Context, app string) error {
	if app == "" {
		return domain.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return s.transaction(ctx, app, false, func(t *tx) error {
		if _, err := t.App(); err != nil {
			return err
		}
		if err := t.checkAccounts(); err != nil {
			return err
		}
		return t.checkAuditSearch()
	})
}

func (t *tx) checkAccounts() error {
	rows, err := t.rows(`SELECT u.id,u.payload,u.status,u.created_at,p.status,p.created_at,p.mfa,p.risk,p.appeal,p.ban_until
 FROM users u LEFT JOIN ops_accounts p ON p.app_id=u.app_id AND p.user_id=u.id WHERE u.app_id=?`, t.app)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var u domain.User
		var id, storedStatus, status string
		var storedAt, at, until int64
		var mfa, risk, appeal bool
		var payload []byte
		if err = rows.Scan(&id, &payload, &storedStatus, &storedAt, &status, &at, &mfa, &risk, &appeal, &until); err != nil {
			return errors.New("account projection incomplete")
		}
		if err = t.open("user", payload, &u); err != nil {
			return err
		}
		if storedStatus != status || storedAt != at || u.ID != id || u.AppID != t.app || u.Status != status || u.CreatedAt.Unix() != at || (u.TOTPSecret != "") != mfa || u.Risk != risk || (u.Appeal != "") != appeal || until != u.BanUntil {
			return errors.New("account projection mismatch")
		}
		counts["total"]++
		counts["active"] += boolInt(status == "active")
		counts["disabled"] += boolInt(status == "disabled")
		counts["mfa"] += boolInt(status == "active" && mfa)
		counts["flagged"] += boolInt(risk)
		counts["appeals"] += boolInt(appeal)
		switch u.Channel {
		case "email", "phone", "other":
			counts[u.Channel]++
		default:
			counts["unknown"]++
		}
	}
	if err = rows.Err(); err != nil {
		return classify(err)
	}
	var size int
	if err = t.one("SELECT COUNT(*) FROM ops_accounts WHERE app_id=?", t.app).Scan(&size); err != nil {
		return classify(err)
	}
	if size != counts["total"] {
		return errors.New("account projection count mismatch")
	}
	actual, err := t.Counters(0, 0)
	if err != nil {
		return err
	}
	for _, metric := range []string{"total", "active", "disabled", "mfa", "flagged", "appeals", "email", "phone", "other", "unknown"} {
		if counts[metric] != actual[0][metric] {
			return errors.New("account summary mismatch")
		}
	}
	return nil
}

func (t *tx) checkAuditSearch() error {
	rows, err := t.rows(`SELECT a.id,a.payload,a.created_at,i.created_at,i.actor_key,i.subject_key,i.action_key,e.user_id,e.created_at,e.kind
 FROM audit_events a LEFT JOIN audit_search i ON a.app_id=i.app_id AND a.id=i.event_id
 LEFT JOIN ops_events e ON e.app_id=a.app_id AND e.event_id=a.id
 WHERE a.app_id=? ORDER BY a.id`, t.app)
	if err != nil {
		return err
	}
	defer rows.Close()
	// Rows for a given event are adjacent. Keep at most three expected keys,
	// and decrypt the authoritative payload only once per event.
	var expected []string
	var previous string
	var kind int
	var seen bool
	for rows.Next() {
		var id, actor, subject, action string
		var at, indexed int64
		var key sql.NullString
		var eventAt, eventKindID sql.NullInt64
		var payload []byte
		if err = rows.Scan(&id, &payload, &at, &indexed, &actor, &subject, &action, &key, &eventAt, &eventKindID); err != nil {
			return errors.New("audit index incomplete")
		}
		if !seen || id != previous {
			if len(expected) != 0 {
				return errors.New("user event index incomplete")
			}
			var a domain.Audit
			if err = t.open("audit", payload, &a); err != nil {
				return err
			}
			if a.ID != id || a.AppID != t.app || a.CreatedAt.Unix() != at || indexed != at || t.auditDigest("actor", a.ActorID) != actor || t.auditDigest("subject", a.SubjectID) != subject || t.auditDigest("action", a.Action) != action {
				return errors.New("audit index mismatch")
			}
			expected = t.eventKeys(a)
			kind = eventKind(a.Action)
			previous, seen = id, true
		}
		if key.Valid {
			pos := slices.Index(expected, key.String)
			if pos < 0 || !eventAt.Valid || eventAt.Int64 != at || !eventKindID.Valid || eventKindID.Int64 != int64(kind) {
				return errors.New("user event index mismatch")
			}
			expected = slices.Delete(expected, pos, pos+1)
		}
	}
	if err = rows.Err(); err != nil {
		return classify(err)
	}
	if len(expected) != 0 {
		return errors.New("user event index incomplete")
	}
	return nil
}
