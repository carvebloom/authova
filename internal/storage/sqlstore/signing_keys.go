package sqlstore

import (
	entsql "entgo.io/ent/dialect/sql"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/signingkey"
)

// CurrentSigningKey reads only the live signer. Fetch a second match to
// detect an ambiguous rotation instead of silently picking one key.
func (t *tx) CurrentSigningKey() (domain.SigningKey, error) {
	rows, err := t.entities().SigningKey.Query().Where(
		signingkey.AppIDEQ(t.app), signingkey.CurrentKeyEQ(1), signingkey.RevokedAtEQ(0),
		// This generated column is the unique lookup path in MySQL. It is
		// deliberately not writable through the generated Ent model.
		func(s *entsql.Selector) { s.Where(entsql.EQ(s.C("current_app_id"), t.app)) },
	).Limit(2).All(t.ctx)
	if err != nil {
		return domain.SigningKey{}, classify(err)
	}
	if len(rows) != 1 {
		return domain.SigningKey{}, domain.ErrUnavailable
	}
	keys, err := t.signingKeyRows(rows, nil)
	if err != nil {
		return domain.SigningKey{}, err
	}
	return keys[0], nil
}

func (t *tx) Keys() ([]domain.SigningKey, error) { return t.signingKeys(false) }

// VerificationKeys excludes expired and revoked history before decryption.
func (t *tx) VerificationKeys() ([]domain.SigningKey, error) { return t.signingKeys(true) }

func (t *tx) signingKeys(verification bool) ([]domain.SigningKey, error) {
	q := t.entities().SigningKey.Query().Where(signingkey.AppIDEQ(t.app)).Order(ent.Desc(signingkey.FieldID))
	if verification {
		q.Where(signingkey.RevokedAtEQ(0), signingkey.Or(signingkey.CurrentKeyEQ(1), signingkey.RetireAtGT(t.store.now().Unix())))
	}
	rows, e := q.All(t.ctx)
	return t.signingKeyRows(rows, e)
}

func (t *tx) RecoveryKeys(after string, limit int) ([]domain.SigningKey, error) {
	if limit < 1 || limit > 1000 {
		return nil, domain.ErrInvalid
	}
	rows, e := t.entities().SigningKey.Query().Where(signingkey.AppIDEQ(t.app), signingkey.IDGT(after)).Order(ent.Asc(signingkey.FieldID)).Limit(limit).All(t.ctx)
	return t.signingKeyRows(rows, e)
}

func (t *tx) signingKeyRows(rows []*ent.SigningKey, e error) ([]domain.SigningKey, error) {
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.SigningKey, 0, len(rows))
	for _, row := range rows {
		var k domain.SigningKey
		if e = t.open("key", row.Payload, &k); e != nil {
			return nil, e
		}
		if row.AppID != t.app || k.AppID != t.app || k.ID == "" || k.ID != row.ID {
			return nil, domain.ErrUnavailable
		}
		k.Current, k.Retire, k.RevokedAt = row.CurrentKey == 1, row.RetireAt, row.RevokedAt
		out = append(out, k)
	}
	return out, nil
}

func (t *tx) PutKey(k domain.SigningKey) error {
	if k.AppID != t.app {
		return domain.ErrForbidden
	}
	b, e := t.seal("key", k)
	if e != nil {
		return e
	}
	q := t.entities().SigningKey.Create().SetAppID(t.app).SetID(k.ID).SetCurrentKey(int8(boolInt(k.Current))).
		SetRetireAt(k.Retire).SetRevokedAt(k.RevokedAt).
		SetPayload(b).
		OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"current_key", "retire_at", "revoked_at", "payload"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().SigningKey.Query().Where(signingkey.AppIDEQ(t.app), signingkey.IDEQ(k.ID)).Exist(t.ctx)
	})
}
