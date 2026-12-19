package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

const (
	accountSelect = "SELECT u.id,u.payload,u.session_epoch,u.status FROM ops_accounts o "
	accountUsers  = " STRAIGHT_JOIN users u ON u.app_id=o.app_id AND u.id=o.user_id WHERE o.app_id=?"
)

// On large tenants MySQL can prefer an app-only lookup and walk every earlier
// page backwards. Pin the matching equality prefix before the two cursor keys.
// Index names are constants from 003_operations, never caller input.
func (t *tx) Directory(f ports.DirectoryFilter) ([]domain.User, error) {
	args := []any{t.app}
	var q string
	switch f.Filter {
	case "":
		q = accountSelect + "FORCE INDEX (ops_accounts_created_idx)" + accountUsers
	case "active", "disabled", "deleted", "quarantined":
		q = accountSelect + "FORCE INDEX (ops_accounts_status_idx)" + accountUsers + " AND o.status=?"
		args = append(args, f.Filter)
	case "risk":
		q = accountSelect + "FORCE INDEX (ops_accounts_risk_idx)" + accountUsers + " AND o.risk=1"
	case "appeal":
		q = accountSelect + "FORCE INDEX (ops_accounts_appeal_idx)" + accountUsers + " AND o.appeal=1"
	case "mfa", "no_mfa":
		q = accountSelect + "FORCE INDEX (ops_accounts_mfa_idx)" + accountUsers + " AND o.mfa=?"
		args = append(args, f.Filter == "mfa")
	default:
		return nil, domain.ErrInvalid
	}
	if f.From != 0 {
		q += " AND o.created_at>=?"
		args = append(args, f.From)
	}
	if f.To != 0 {
		q += " AND o.created_at<?"
		args = append(args, f.To)
	}
	if f.ID != "" {
		q += " AND (o.created_at<? OR (o.created_at=? AND o.user_id<?))"
		args = append(args, f.Before, f.Before, f.ID)
	}
	return t.accountRows(q+" ORDER BY o.created_at DESC,o.user_id DESC LIMIT ?", args, f.Limit)
}

func (t *tx) ExpiringBans(until int64, after string, now int64, n int) ([]ports.ExpiringBan, error) {
	if n < 1 || n > 100 {
		return nil, domain.ErrInvalid
	}
	const query = `SELECT o.user_id,u.session_epoch,o.ban_until
 FROM ops_accounts o FORCE INDEX (ops_accounts_expiry_idx)
 STRAIGHT_JOIN users u ON u.app_id=o.app_id AND u.id=o.user_id
 WHERE o.app_id=? AND o.status='disabled' AND o.ban_until>0 AND o.ban_until<=?
 AND (o.ban_until>? OR (o.ban_until=? AND o.user_id>?))
 ORDER BY o.ban_until,o.user_id LIMIT ?`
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

func (t *tx) accountRows(q string, args []any, n int) ([]domain.User, error) {
	if n < 1 || n > 101 {
		return nil, domain.ErrInvalid
	}
	rows, e := t.rows(q, append(args, n)...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := make([]domain.User, 0, n)
	for rows.Next() {
		var b []byte
		var epoch int64
		var id, status string
		if e = rows.Scan(&id, &b, &epoch, &status); e != nil {
			return nil, classify(e)
		}
		u, err := t.decodeUser(id, b, epoch, status)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, classify(rows.Err())
}
