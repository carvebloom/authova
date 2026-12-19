package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/auditevent"
	"github.com/carvebloom/authova/internal/ent/idempotencyreceipt"
	"github.com/carvebloom/authova/internal/ports"
)

func (t *tx) Audit(a domain.Audit) error {
	if !t.write || a.AppID != t.app {
		return domain.ErrForbidden
	}
	data, e := t.seal("audit", a)
	if e != nil {
		return e
	}
	insert := t.entities().AuditEvent.Create().SetAppID(t.app).SetID(a.ID).SetCreatedAt(a.CreatedAt.Unix()).SetPayload(data)
	if t.app != "" {
		insert.SetActionKey(t.auditDigest("action", a.Action)).SetActorKey(t.auditDigest("actor", a.ActorID)).SetSubjectKey(t.auditDigest("subject", a.SubjectID))
	} else {
		insert.SetActionKey("").SetActorKey("").SetSubjectKey("")
	}
	if _, e = insert.Save(t.ctx); e != nil {
		return classify(e)
	}
	return t.projectEvent(a, userLogin)
}

func (t *tx) Audits(after string, n int) ([]domain.Audit, error) {
	query := t.entities().AuditEvent.Query().Where(auditevent.AppIDEQ(t.app))
	if after != "" {
		query = query.Where(auditevent.IDLT(after))
	}
	rows, e := query.Order(ent.Desc(auditevent.FieldID)).Limit(n).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.Audit, 0, len(rows))
	for _, row := range rows {
		var a domain.Audit
		if e = t.open("audit", row.Payload, &a); e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, nil
}

func (t *tx) Idempotency(key, fingerprint string) ([]byte, error) {
	q := t.entities().IdempotencyReceipt.Query().Where(idempotencyreceipt.AppIDEQ(t.app), idempotencyreceipt.IDEQ(key))
	if t.write {
		q.ForUpdate()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	if row.Fingerprint != fingerprint || row.ExpiresAt <= t.store.now().Unix() {
		return nil, domain.ErrConflict
	}
	return t.store.vault.Open(t.app+":idempotency", row.Payload)
}

func (t *tx) PutIdempotency(key, fingerprint string, payload []byte, expires int64) error {
	if !t.write {
		return domain.ErrForbidden
	}
	data, e := t.store.vault.Seal(t.app+":idempotency", payload)
	if e != nil {
		return e
	}
	_, e = t.entities().IdempotencyReceipt.Create().SetAppID(t.app).SetID(key).SetFingerprint(fingerprint).SetExpiresAt(expires).SetPayload(data).Save(t.ctx)
	return classify(e)
}

// Operations queries share the caller's app transaction. Push filters and
// pagination down to SQL before opening any encrypted payloads.
func (t *tx) RecentAudits(since int64, n int) ([]domain.Audit, error) {
	q := t.entities().AuditEvent.Query().Where(auditevent.AppIDEQ(t.app), auditevent.CreatedAtGTE(since))
	rows, e := q.Order(ent.Desc(auditevent.FieldCreatedAt), ent.Desc(auditevent.FieldID)).Limit(n).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.Audit, len(rows))
	for i, row := range rows {
		if e = t.open("audit", row.Payload, &out[i]); e != nil {
			return nil, e
		}
	}
	return out, nil
}

// Independent purpose keys prevent correlating search tokens across fields or Apps.
func (t *tx) auditDigest(field, value string) string {
	return t.store.vault.Digest(t.app+":audit:"+field, value)[:36]
}
func (t *tx) SearchAudit(f ports.AuditFilter) ([]domain.Audit, error) {
	q := "SELECT id,created_at,payload FROM audit_events WHERE app_id=?"
	args := []any{t.app}
	if f.Actor != "" {
		q += " AND actor_key=?"
		args = append(args, t.auditDigest("actor", f.Actor))
	}
	if f.Subject != "" {
		q += " AND subject_key=?"
		args = append(args, t.auditDigest("subject", f.Subject))
	}
	if f.Action != "" {
		q += " AND action_key=?"
		args = append(args, t.auditDigest("action", f.Action))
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
	q += " ORDER BY created_at DESC,id DESC LIMIT 21"
	rows, err := t.rows(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Audit{}
	for rows.Next() {
		var b []byte
		var event string
		var at int64
		if err = rows.Scan(&event, &at, &b); err != nil {
			return nil, classify(err)
		}
		var a domain.Audit
		if err = t.open("audit", b, &a); err != nil {
			return nil, err
		}
		if a.ID != event || a.AppID != t.app || a.CreatedAt.Unix() != at || f.Actor != "" && f.Actor != a.ActorID || f.Subject != "" && f.Subject != a.SubjectID || f.Action != "" && f.Action != a.Action {
			return nil, domain.ErrUnavailable
		}
		out = append(out, a)
	}
	return out, classify(rows.Err())
}
