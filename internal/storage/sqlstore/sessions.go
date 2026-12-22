package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/session"
)

func (t *tx) Session(id string, lock bool) (domain.Session, error) {
	q := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.IDEQ(id))
	if lock && t.write {
		q.ForUpdate()
	}
	return t.readSession(q)
}

func (t *tx) SessionByHandle(digest string) (domain.Session, error) {
	q := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.HandleDigestEQ(digest))
	return t.readSession(q)
}

func (t *tx) readSession(q *ent.SessionQuery) (domain.Session, error) {
	row, err := q.Only(t.ctx)
	if err != nil {
		return domain.Session{}, classify(err)
	}
	return t.decodeSession(row)
}

// The encrypted record and indexed columns must describe the same session.
// Bulk revocation updates only the status column, which remains authoritative.
func (t *tx) decodeSession(row *ent.Session) (domain.Session, error) {
	var v domain.Session
	if err := t.open("session", row.Payload, &v); err != nil {
		return domain.Session{}, err
	}
	if row.AppID != t.app || v.ID != row.ID || v.UserID != row.UserID || v.HandleDigest != row.HandleDigest ||
		v.Epoch != row.SessionEpoch || v.ExpiresAt.Unix() != row.ExpiresAt {
		return domain.Session{}, domain.ErrUnavailable
	}
	v.Status = row.Status
	return v, nil
}

func (t *tx) Sessions(userID, after string, limit int) ([]domain.Session, error) {
	q := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.IDGT(after)).Order(ent.Asc(session.FieldID))
	return t.sessionPage(q, limit)
}

func (t *tx) sessionPage(q *ent.SessionQuery, limit int) ([]domain.Session, error) {
	if limit < 1 || limit > 101 {
		return nil, domain.ErrInvalid
	}
	rows, err := q.Limit(limit).All(t.ctx)
	if err != nil {
		return nil, classify(err)
	}
	items := make([]domain.Session, len(rows))
	for i, row := range rows {
		items[i], err = t.decodeSession(row)
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (t *tx) PutSession(s domain.Session) error {
	b, e := t.seal("session", s)
	if e != nil {
		return e
	}
	q := t.entities().Session.Create().SetAppID(t.app).SetID(s.ID).
		SetUserID(s.UserID).SetHandleDigest(s.HandleDigest).
		SetStatus(s.Status).
		SetSessionEpoch(s.Epoch).
		SetExpiresAt(s.ExpiresAt.Unix()).
		SetPayload(b).
		OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"status", "session_epoch", "expires_at", "payload"})...)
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
	q := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.UserIDEQ(userID))
	if before != "" {
		q = q.Where(session.IDLT(before))
	}
	return t.sessionPage(q.Order(ent.Desc(session.FieldID)), limit)
}

func (t *tx) ActiveForUser(userID string, epoch, at int64) (int, error) {
	n, err := t.entities().Session.Query().
		Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.SessionEpochEQ(epoch), session.StatusEQ("active"), session.ExpiresAtGT(at)).Count(t.ctx)
	return n, classify(err)
}

// The caller already holds the user row lock. Read current (locking) rows
// ordered by UUIDv7, keeping room for the session in this same transaction.
func (t *tx) ApplySessionLimit(userID string, epoch, at int64, p domain.SessionPolicy) (int, error) {
	if !t.write || !p.Valid() || p.Limit == 0 {
		return 0, domain.ErrInvalid
	}
	ids, err := t.entities().Session.Query().
		Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.SessionEpochEQ(epoch), session.StatusEQ("active"), session.ExpiresAtGT(at)).
		Order(ent.Desc(session.FieldID)).Limit(p.Limit).ForUpdate().IDs(t.ctx)
	if err != nil {
		return 0, classify(err)
	}
	if len(ids) < p.Limit {
		return 0, nil
	}
	if p.Overflow == "reject" {
		return 0, domain.ErrForbidden
	}
	n, err := t.entities().Session.Update().
		Where(session.AppIDEQ(t.app), session.UserIDEQ(userID), session.SessionEpochEQ(epoch), session.StatusEQ("active"), session.ExpiresAtGT(at), session.IDLTE(ids[len(ids)-1])).
		SetStatus("revoked").
		Save(t.ctx)
	return n, classify(err)
}
