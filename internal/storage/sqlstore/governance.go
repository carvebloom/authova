package sqlstore

import (
	"database/sql"
	"errors"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func (t *tx) Rule(principal string, lock bool) (ports.Rule, error) {
	r := ports.Rule{Principal: principal, Profile: "default"}
	err := t.one("SELECT profile,expires_at,revision FROM operation_rules WHERE app_id=? AND principal=?"+t.lock(lock), t.app, principal).Scan(&r.Profile, &r.Expires, &r.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	return r, classify(err)
}
func (t *tx) casUpdate(q string, args ...any) error {
	if !t.write {
		return domain.ErrForbidden
	}
	result, err := t.sql.ExecContext(t.ctx, q, args...)
	if err != nil {
		return classify(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return classify(err)
	}
	if n != 1 {
		return domain.ErrConflict
	}
	return nil
}
func (t *tx) SaveRule(r ports.Rule) error {
	if r.Revision == 0 {
		return t.exec("INSERT INTO operation_rules(app_id,principal,profile,expires_at,revision) VALUES(?,?,?,?,1)", t.app, r.Principal, r.Profile, r.Expires)
	}
	return t.casUpdate("UPDATE operation_rules SET profile=?,expires_at=?,revision=revision+1 WHERE app_id=? AND principal=? AND revision=?", r.Profile, r.Expires, t.app, r.Principal, r.Revision)
}
func (t *tx) CurrentManager(id string, platform bool) (string, error) {
	if platform {
		copy := *t
		copy.app = ""
		op, err := (&platformTx{&copy}).Operator(id, t.write)
		if err != nil {
			return "", err
		}
		if op.Status != "active" {
			return "", domain.ErrForbidden
		}
		return op.Role, nil
	}
	return t.AdminRole(id)
}

const workSelect = "SELECT id,kind,state,revision,expires_at,payload FROM operation_work WHERE app_id=?"

func (t *tx) readWork(row interface{ Scan(...any) error }) (ports.Work, error) {
	var w ports.Work
	var sealed []byte
	if err := row.Scan(&w.ID, &w.Kind, &w.State, &w.Revision, &w.Expires, &sealed); err != nil {
		return w, classify(err)
	}
	var err error
	w.Payload, err = t.store.vault.Open(t.app+":operation-work:"+w.ID, sealed)
	return w, err
}
func (t *tx) Work(id string, lock bool) (ports.Work, error) {
	return t.readWork(t.one(workSelect+" AND id=?"+t.lock(lock), t.app, id))
}
func (t *tx) NextWork(now int64) (ports.Work, error) {
	if !t.write {
		return ports.Work{}, domain.ErrForbidden
	}
	return t.readWork(t.one(workSelect+" AND state='queued' AND expires_at>? ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED", t.app, now))
}
func (t *tx) WorkList(before string, now int64) ([]ports.Work, error) {
	q := workSelect + " AND expires_at>?"
	args := []any{t.app, now}
	if before != "" {
		q += " AND id<?"
		args = append(args, before)
	}
	rows, err := t.rows(q+" ORDER BY id DESC LIMIT 21", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.Work{}
	for rows.Next() {
		w, err := t.readWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, classify(rows.Err())
}
func (t *tx) SaveWork(w ports.Work) error {
	if len(w.Payload) > 128*1024 || w.ID == "" {
		return domain.ErrInvalid
	}
	encrypted, err := t.store.vault.Seal(t.app+":operation-work:"+w.ID, w.Payload)
	if err != nil {
		return err
	}
	if w.Revision == 0 {
		return t.exec("INSERT INTO operation_work(app_id,id,kind,state,revision,expires_at,payload) VALUES(?,?,?,?,1,?,?)", t.app, w.ID, w.Kind, w.State, w.Expires, encrypted)
	}
	return t.casUpdate("UPDATE operation_work SET state=?,revision=revision+1,payload=? WHERE app_id=? AND id=? AND revision=?", w.State, encrypted, t.app, w.ID, w.Revision)
}
func (t *tx) AccountFacts(after string, from, to int64, limit int) ([]ports.AccountFact, error) {
	if limit < 1 || limit > 5001 || to <= from {
		return nil, domain.ErrInvalid
	}
	rows, err := t.rows("SELECT user_id,created_at,status='disabled',mfa,risk,appeal FROM ops_accounts WHERE app_id=? AND created_at>=? AND created_at<? AND (created_at>? OR user_id>?) ORDER BY created_at,user_id LIMIT ?", t.app, from, to, from, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.AccountFact{}
	for rows.Next() {
		var a ports.AccountFact
		if err = rows.Scan(&a.ID, &a.Created, &a.Disabled, &a.MFA, &a.Risk, &a.Appeal); err != nil {
			return nil, classify(err)
		}
		out = append(out, a)
	}
	return out, classify(rows.Err())
}

func (t *tx) ActiveReports() (int, error) {
	var n int
	err := t.one("SELECT COUNT(*) FROM operation_work WHERE app_id=? AND state IN ('queued','paused') AND expires_at>UNIX_TIMESTAMP()", t.app).Scan(&n)
	return n, classify(err)
}

func (p *platformTx) ReportApps(cursor string, now int64) ([]string, error) {
	rows, e := p.rows("SELECT DISTINCT app_id FROM operation_work WHERE state='queued' AND app_id>? AND expires_at>? ORDER BY app_id LIMIT 50", cursor, now)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return nil, classify(e)
		}
		ids = append(ids, id)
	}
	return ids, classify(rows.Err())
}
