package sqlstore

import (
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

const accountSelect = "SELECT id,directory_payload,session_epoch,status,created_at,risk,appeal,mfa,ban_until FROM users "
const accountUsers = " WHERE app_id=?"

// On large tenants MySQL can prefer an app-only lookup and walk every earlier
// page backwards. Pin the matching equality prefix before the two cursor keys.
// Index names are constants from 006_fold_indexes, never caller input.
func (t *tx) Directory(f ports.DirectoryFilter) ([]ports.DirectoryEntry, error) {
	args := []any{t.app}
	var q string
	switch f.Filter {
	case "":
		q = accountSelect + "FORCE INDEX (users_created_idx)" + accountUsers
	case "active", "disabled", "deleted", "quarantined":
		q = accountSelect + "FORCE INDEX (users_status_idx)" + accountUsers + " AND status=?"
		args = append(args, f.Filter)
	case "risk":
		q = accountSelect + "FORCE INDEX (users_risk_idx)" + accountUsers + " AND risk=1"
	case "appeal":
		q = accountSelect + "FORCE INDEX (users_appeal_idx)" + accountUsers + " AND appeal=1"
	case "mfa", "no_mfa":
		q = accountSelect + "FORCE INDEX (users_mfa_idx)" + accountUsers + " AND mfa=?"
		args = append(args, f.Filter == "mfa")
	default:
		return nil, domain.ErrInvalid
	}
	if f.From != 0 {
		q += " AND created_at>=?"
		args = append(args, f.From)
	}
	if f.To != 0 {
		q += " AND created_at<?"
		args = append(args, f.To)
	}
	if f.ID != "" {
		q += " AND (created_at<? OR (created_at=? AND id<?))"
		args = append(args, f.Before, f.Before, f.ID)
	}
	return t.accountRows(q+" ORDER BY created_at DESC,id DESC LIMIT ?", args, f.Limit)
}

func (t *tx) ExpiringBans(until int64, after string, now int64, n int) ([]ports.ExpiringBan, error) {
	if n < 1 || n > 100 {
		return nil, domain.ErrInvalid
	}
	const query = `SELECT id,session_epoch,ban_until
 FROM users FORCE INDEX (users_expiry_idx)
 WHERE app_id=? AND status='disabled' AND ban_until>0 AND ban_until<=?
 AND (ban_until>? OR (ban_until=? AND id>?))
 ORDER BY ban_until,id LIMIT ?`
	rows, err := t.rows(query, t.app, now, until, until, after, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []ports.ExpiringBan
	for rows.Next() {
		var c ports.ExpiringBan
		if err := rows.Scan(&c.ID, &c.Epoch, &c.BanUntil); err != nil {
			return nil, classify(err)
		}
		candidates = append(candidates, c)
	}
	return candidates, classify(rows.Err())
}

func (t *tx) accountRows(q string, args []any, n int) ([]ports.DirectoryEntry, error) {
	if n < 1 || n > 101 {
		return nil, domain.ErrInvalid
	}
	rows, e := t.rows(q, append(args, n)...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := make([]ports.DirectoryEntry, 0, n)
	for rows.Next() {
		var b []byte
		var u ports.DirectoryEntry
		var created int64
		if e = rows.Scan(&u.ID, &b, &u.Epoch, &u.Status, &created, &u.Risk, &u.Appeal, &u.MFA, &u.BanUntil); e != nil {
			return nil, classify(e)
		}
		profile, err := t.readDirectory(u.ID, b)
		if err != nil {
			return nil, err
		}
		u.AppID = t.app
		u.CreatedAt = time.Unix(created, 0).UTC()
		u.DisplayName, u.ReviewVersion = profile.Name, profile.Revision
		u.ResetRequired, u.Password = profile.Reset, profile.Password
		out = append(out, u)
	}
	return out, classify(rows.Err())
}
