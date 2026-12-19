package sqlstore

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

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
func (t *tx) NextWork(now time.Time) (ports.Work, error) {
	if !t.write {
		return ports.Work{}, domain.ErrForbidden
	}
	return t.readWork(t.one(workSelect+" AND state='queued' AND expires_at>? AND served_at<=? ORDER BY served_at,id LIMIT 1 FOR UPDATE SKIP LOCKED", t.app, now.Unix(), now.UnixMicro()))
}
func (t *tx) WorkList(f ports.WorkFilter) ([]ports.Work, error) {
	q := workSelect + " AND expires_at>?"
	args := []any{t.app, f.Now}
	before := f.Before
	if f.Maker != "" {
		q += " AND maker_key=?"
		args = append(args, t.makerKey(f.Maker, f.Platform))
	}
	if f.ReviewsOnly {
		q += " AND kind='review'"
	}
	if before != "" {
		q += " AND id<?"
		args = append(args, before)
	}
	rows, err := t.rows(q+" ORDER BY id DESC LIMIT ?", append(args, ports.WorkPageSize+1)...)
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
		key, e := t.workKey(w.ID, w.Payload)
		if e != nil {
			return e
		}
		return t.exec("INSERT INTO operation_work(app_id,id,kind,state,revision,expires_at,payload,maker_key,served_at) VALUES(?,?,?,?,1,?,?,?,?)", t.app, w.ID, w.Kind, w.State, w.Expires, encrypted, key, t.store.now().UnixMicro())
	}
	return t.casUpdate("UPDATE operation_work SET state=?,revision=revision+1,payload=?,served_at=? WHERE app_id=? AND id=? AND revision=?", w.State, encrypted, t.store.now().UnixMicro(), t.app, w.ID, w.Revision)
}
func (t *tx) AccountFacts(after string, from, to int64, limit int) ([]ports.AccountFact, error) {
	if limit < 1 || limit > ports.MaxReportRowsPerBatch+1 || to <= from {
		return nil, domain.ErrInvalid
	}
	// Keep both cursor columns in the range, including timestamp ties. An
	// app-only scan grows with every checkpoint even with a small LIMIT.
	const facts = `SELECT user_id,created_at,status='disabled',mfa,risk,appeal
 FROM ops_accounts FORCE INDEX (ops_accounts_created_idx)
 WHERE app_id=? AND created_at<? AND (created_at>? OR (created_at=? AND user_id>?))
 ORDER BY created_at,user_id LIMIT ?`
	rows, err := t.rows(facts, t.app, to, from, from, after, limit)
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

func (t *tx) ActiveReports(now int64) (int, error) {
	var n int
	err := t.one("SELECT COUNT(*) FROM operation_work WHERE app_id=? AND state IN ('queued','paused') AND expires_at>?", t.app, now).Scan(&n)
	return n, classify(err)
}

func (p *platformTx) ReportApps(cursor string, now time.Time) ([]string, error) {
	rows, e := p.rows("SELECT DISTINCT w.app_id FROM operation_work w JOIN apps a ON a.id=w.app_id WHERE a.status='active' AND w.state='queued' AND w.app_id>? AND w.expires_at>? AND w.served_at<=? ORDER BY w.app_id LIMIT ?", cursor, now.Unix(), now.UnixMicro(), ports.ReportAppPageSize)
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

func (t *tx) makerKey(id string, platform bool) string {
	kind := "app"
	if platform {
		kind = "platform"
	}
	return t.store.vault.Digest(t.app+":work-maker:"+kind, id)[:36]
}
func (t *tx) workKey(id string, data []byte) (string, error) {
	var m struct {
		ID, Maker string
		Platform  bool
	}
	if json.Unmarshal(data, &m) != nil || m.ID != id || m.Maker == "" {
		return "", domain.ErrUnavailable
	}
	return t.makerKey(m.Maker, m.Platform), nil
}
func (t *tx) backfillWorkKey(id string, sealed []byte) error {
	data, e := t.store.vault.Open(t.app+":operation-work:"+id, sealed)
	if e != nil {
		return e
	}
	key, e := t.workKey(id, data)
	if e != nil {
		return e
	}
	return t.casUpdate("UPDATE operation_work SET maker_key=? WHERE app_id=? AND id=?", key, t.app, id)
}

// A committed batch changes revision. Never delay a newer checkpoint.
func (t *tx) DeferWork(id string, revision, untilMicros int64) error {
	if !t.write {
		return domain.ErrForbidden
	}
	return t.casUpdate("UPDATE operation_work SET served_at=? WHERE app_id=? AND id=? AND revision=? AND state='queued'", untilMicros, t.app, id, revision)
}
