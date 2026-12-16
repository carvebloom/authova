package sqlstore

import (
	"context"
	"errors"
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
	rows, err := t.rows(`SELECT u.id,u.payload,p.status,p.created_at,p.mfa,p.risk,p.appeal,p.ban_until
 FROM users u LEFT JOIN ops_accounts p ON p.app_id=u.app_id AND p.user_id=u.id WHERE u.app_id=?`, t.app)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var u domain.User
		var id, status string
		var at, until int64
		var mfa, risk, appeal bool
		var payload []byte
		if err = rows.Scan(&id, &payload, &status, &at, &mfa, &risk, &appeal, &until); err != nil {
			return errors.New("account projection incomplete")
		}
		if err = t.open("user", payload, &u); err != nil {
			return err
		}
		if u.ID != id || u.AppID != t.app || u.Status != status || u.CreatedAt.Unix() != at || (u.TOTPSecret != "") != mfa || u.Risk != risk || (u.Appeal != "") != appeal || until != u.BanUntil {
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
	rows, err := t.rows(`SELECT a.id,a.payload,a.created_at,i.created_at,i.actor_key,i.subject_key,i.action_key
 FROM audit_events a LEFT JOIN audit_search i ON a.app_id=i.app_id AND a.id=i.event_id WHERE a.app_id=?`, t.app)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, actor, subject, action string
		var at, indexed int64
		var payload []byte
		var a domain.Audit
		if err = rows.Scan(&id, &payload, &at, &indexed, &actor, &subject, &action); err != nil {
			return errors.New("audit index incomplete")
		}
		if err = t.open("audit", payload, &a); err != nil {
			return err
		}
		if a.ID != id || a.AppID != t.app || a.CreatedAt.Unix() != at || indexed != at || t.auditDigest("actor", a.ActorID) != actor || t.auditDigest("subject", a.SubjectID) != subject || t.auditDigest("action", a.Action) != action {
			return errors.New("audit index mismatch")
		}
	}
	return classify(rows.Err())
}
