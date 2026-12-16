package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/session"
)

func (t *tx) Session(id string, lock bool) (domain.Session, error) {
	var out domain.Session
	q := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.IDEQ(id))
	if lock && t.write {
		q.ForUpdate()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return out, classify(e)
	}
	e = t.open("session", row.Payload, &out)
	out.Status = row.Status
	return out, e
}
func (t *tx) SessionByHandle(digest string) (domain.Session, error) {
	row, e := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.HandleDigestEQ(digest)).Only(t.ctx)
	if e != nil {
		return domain.Session{}, classify(e)
	}
	return t.Session(row.ID, false)
}
func (t *tx) Sessions(userID, after string, limit int) ([]domain.Session, error) {
	if limit < 1 || limit > 101 {
		return nil, domain.ErrInvalid
	}
	rows, e := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.IDGT(after)).Order(ent.Asc(session.FieldID)).Limit(limit).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.Session, 0, len(rows))
	for _, row := range rows {
		var v domain.Session
		if e = t.open("session", row.Payload, &v); e != nil {
			return nil, e
		}
		v.Status = row.Status
		out = append(out, v)
	}
	return out, nil
}
func (t *tx) PutSession(s domain.Session) error {
	b, e := t.seal("session", s)
	if e != nil {
		return e
	}
	q := t.entities().Session.Create().SetAppID(t.app).SetID(s.ID).SetUserID(s.UserID).SetHandleDigest(s.HandleDigest).SetStatus(s.Status).SetSessionEpoch(s.Epoch).SetExpiresAt(s.ExpiresAt.Unix()).SetPayload(b).OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"status", "session_epoch", "expires_at", "payload"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.IDEQ(s.ID)).Exist(t.ctx)
	})
}
func (t *tx) RevokeSessions(userID string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, e := t.entities().Session.Update().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID)).SetStatus("revoked").Save(t.ctx)
	return classify(e)
}

func (t *tx) LiveSessionCount(at int64) (int, error) {
	n, e := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.StatusEQ("active"), session.ExpiresAtGT(at)).Count(t.ctx)
	return n, classify(e)
}

func (t *tx) DeviceSessions(userID, before string, limit int) ([]domain.Session, error) {
	if limit < 1 || limit > 101 {
		return nil, domain.ErrInvalid
	}
	q := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID))
	if before != "" {
		q = q.Where(session.IDLT(before))
	}
	rows, err := q.Order(ent.Desc(session.FieldID)).Limit(limit).All(t.ctx)
	if err != nil {
		return nil, classify(err)
	}
	items := make([]domain.Session, len(rows))
	for i, row := range rows {
		if err = t.open("session", row.Payload, &items[i]); err != nil {
			return nil, err
		}
		items[i].Status = row.Status
	}
	return items, nil
}
func (t *tx) ActiveForUser(userID string, epoch, at int64) (int, error) {
	n, err := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.SessionEpochEQ(epoch), session.StatusEQ("active"), session.ExpiresAtGT(at)).Count(t.ctx)
	return n, classify(err)
}

// The caller already holds the user row lock. Read current (locking) rows
// ordered by UUIDv7, keeping room for the session in this same transaction.
func (t *tx) ApplySessionLimit(userID string, epoch, at int64, p domain.SessionPolicy) (int, error) {
	if !t.write || !p.Valid() || p.Limit == 0 {
		return 0, domain.ErrInvalid
	}
	ids, err := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.SessionEpochEQ(epoch), session.StatusEQ("active"), session.ExpiresAtGT(at)).Order(ent.Desc(session.FieldID)).Limit(p.Limit).ForUpdate().IDs(t.ctx)
	if err != nil {
		return 0, classify(err)
	}
	if len(ids) < p.Limit {
		return 0, nil
	}
	if p.Overflow == "reject" {
		return 0, domain.ErrForbidden
	}
	n, err := t.entities().Session.Update().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.SessionEpochEQ(epoch), session.StatusEQ("active"), session.ExpiresAtGT(at), session.IDLTE(ids[len(ids)-1])).SetStatus("revoked").Save(t.ctx)
	return n, classify(err)
}
