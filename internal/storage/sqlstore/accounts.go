package sqlstore

import (
	entsql "entgo.io/ent/dialect/sql"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/admingrant"
	"github.com/carvebloom/authova/internal/ent/externalidentity"
	"github.com/carvebloom/authova/internal/ent/identifier"
	"github.com/carvebloom/authova/internal/ent/user"
	"github.com/carvebloom/authova/internal/ports"
)

func (t *tx) User(id string, lock bool) (domain.User, error) {
	var u domain.User
	q := t.entities().User.Query().Where(user.AppIDEQ(t.app), user.IDEQ(id))
	if lock && t.write {
		q.ForUpdate()
	}
	row, e := q.Select(user.FieldID, user.FieldPayload, user.FieldSessionEpoch, user.FieldStatus).Only(t.ctx)
	if e != nil {
		return u, classify(e)
	}
	return t.decodeUser(row.ID, row.Payload, row.SessionEpoch, row.Status)
}

// Bind the sealed account to its indexed identity on every read path.
// Session epoch and status remain authoritative in the indexed columns.
func (t *tx) decodeUser(id string, payload []byte, epoch int64, status string) (domain.User, error) {
	var u domain.User
	if err := t.open("user", payload, &u); err != nil {
		return domain.User{}, err
	}
	if u.AppID != t.app || u.ID != id {
		return domain.User{}, domain.ErrUnavailable
	}
	u.Status, u.Epoch = status, epoch
	return u, nil
}

func (t *tx) FindUser(kind, digest string) (domain.User, error) {
	owner, e := t.IdentifierOwner(kind, digest)
	if e != nil {
		return domain.User{}, e
	}
	return t.User(owner, false)
}

func (t *tx) IdentifierOwner(kind, digest string) (string, error) {
	row, err := t.entities().Identifier.Query().Where(identifier.AppIDEQ(t.app), identifier.KindEQ(kind), identifier.IDEQ(digest)).Select(identifier.FieldUserID).Only(t.ctx)
	if err != nil {
		return "", classify(err)
	}
	if row.UserID == "" {
		return "", domain.ErrUnavailable
	}
	return row.UserID, nil
}

func (t *tx) Users(after string, n int) ([]domain.User, error) {
	return t.userPage(after, n, false)
}

func (t *tx) RecoveryUsers(after string, n int) ([]domain.User, error) {
	if !t.write || t.app == "" {
		return nil, domain.ErrForbidden
	}
	if n < 1 || n > ports.MaxRecoveryPage {
		return nil, domain.ErrInvalid
	}
	return t.userPage(after, n, true)
}

func (t *tx) userPage(after string, n int, lock bool) ([]domain.User, error) {
	q := t.entities().User.Query().
		Where(user.AppIDEQ(t.app), user.IDGT(after)).
		Order(ent.Asc(user.FieldID)).Limit(n)
	if lock {
		q.ForUpdate()
	}
	rows, e := q.Select(user.FieldID, user.FieldPayload, user.FieldSessionEpoch, user.FieldStatus).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.User, 0, len(rows))
	for _, row := range rows {
		u, err := t.decodeUser(row.ID, row.Payload, row.SessionEpoch, row.Status)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}
func (t *tx) CreateUser(u domain.User, kind, digest string) error {
	switch kind {
	case "email", "phone":
		u.Channel = kind
	default:
		u.Channel = "other"
	}
	if u.AppID != t.app {
		return domain.ErrForbidden
	}
	profile, e := t.sealDirectory(u)
	if e != nil {
		return e
	}
	b, e := t.seal("user", u)
	if e != nil {
		return e
	}
	if !t.write {
		return domain.ErrForbidden
	}
	if _, e = t.entities().User.Create().SetID(u.ID).SetAppID(t.app).SetStatus(u.Status).SetSessionEpoch(u.Epoch).SetCreatedAt(u.CreatedAt.Unix()).
		SetMfa(int8(boolInt(u.TOTPSecret != ""))).SetRisk(int8(boolInt(u.Risk))).
		SetAppeal(int8(boolInt(u.Appeal != ""))).SetBanUntil(u.BanUntil).SetLastLogin(0).SetDirectoryPayload(profile).SetPayload(b).Save(t.ctx); e != nil {
		return classify(e)
	}

	if e = t.projectAccount(u, true); e != nil {
		return e
	}
	if kind != "" {
		_, e = t.entities().Identifier.Create().SetAppID(t.app).SetKind(kind).SetID(digest).SetUserID(u.ID).Save(t.ctx)
		return classify(e)
	}
	return nil
}
func (t *tx) PutUser(u domain.User) error {
	if u.AppID != t.app {
		return domain.ErrForbidden
	}
	profile, e := t.sealDirectory(u)
	if e != nil {
		return e
	}
	b, e := t.seal("user", u)
	if e != nil {
		return e
	}
	if !t.write {
		return domain.ErrForbidden
	}
	// Lock and count the previous flags before replacing them. Keep last_login intact.
	if e = t.projectAccount(u, false); e != nil {
		return e
	}
	_, e = t.entities().User.Update().Where(user.AppIDEQ(t.app), user.IDEQ(u.ID)).SetStatus(u.Status).SetSessionEpoch(u.Epoch).
		SetMfa(int8(boolInt(u.TOTPSecret != ""))).SetRisk(int8(boolInt(u.Risk))).
		SetAppeal(int8(boolInt(u.Appeal != ""))).SetBanUntil(u.BanUntil).SetDirectoryPayload(profile).SetPayload(b).Save(t.ctx)
	return classify(e)
}
func (t *tx) ReplaceIdentifier(user, kind, old, new string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	if _, e := t.entities().Identifier.Delete().
		Where(identifier.AppIDEQ(t.app), identifier.KindEQ(kind), identifier.IDEQ(old), identifier.UserIDEQ(user)).Exec(t.ctx); e != nil {
		return classify(e)
	}
	_, e := t.entities().Identifier.Create().SetAppID(t.app).SetKind(kind).SetID(new).SetUserID(user).Save(t.ctx)
	return classify(e)
}

func (t *tx) EraseIdentifiers(user string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	if _, e := t.entities().Identifier.Delete().Where(identifier.AppIDEQ(t.app), identifier.UserIDEQ(user)).Exec(t.ctx); e != nil {
		return classify(e)
	}
	_, e := t.entities().ExternalIdentity.Delete().Where(externalidentity.AppIDEQ(t.app), externalidentity.UserIDEQ(user)).Exec(t.ctx)
	return classify(e)
}

func (t *tx) UnbindExternal(user, connection string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, e := t.entities().ExternalIdentity.Delete().
		Where(externalidentity.AppIDEQ(t.app), externalidentity.UserIDEQ(user), externalidentity.ConnectionIDEQ(connection)).Exec(t.ctx)
	return classify(e)
}

func (t *tx) ExternalBindings(user string) ([]domain.ExternalBinding, error) {
	out := []domain.ExternalBinding{}
	e := t.entities().ExternalIdentity.Query().
		Where(externalidentity.AppIDEQ(t.app), externalidentity.UserIDEQ(user)).
		Order(ent.Asc(externalidentity.FieldConnectionID)).GroupBy(externalidentity.FieldConnectionID).Aggregate(ent.As(ent.Count(), "identity_count")).Scan(t.ctx, &out)
	return out, classify(e)
}

func (t *tx) AdminRole(id string) (string, error) {
	row, e := t.entities().AdminGrant.Query().
		Where(admingrant.AppIDEQ(t.app), admingrant.IDEQ(id), func(s *entsql.Selector) {
			s.
				Where(t.activeAdminUser(s))
		}).Only(t.ctx)
	if e != nil {
		return "", classify(e)
	}
	return row.Role, nil
}
func (t *tx) activeAdminUser(s *entsql.Selector) *entsql.Predicate {
	u := entsql.Table(user.Table)
	sub := entsql.Select(u.C(user.FieldID)).From(u).Where(entsql.And(entsql.EQ(u.C(user.FieldAppID), t.app), entsql.EQ(u.C(user.FieldStatus), "active")))
	return entsql.In(s.C(admingrant.FieldID), sub)
}

func (t *tx) SetAdminRole(id, role string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	if role == "" {
		_, e := t.entities().AdminGrant.Delete().Where(admingrant.AppIDEQ(t.app), admingrant.IDEQ(id)).Exec(t.ctx)
		return classify(e)
	}
	q := t.entities().AdminGrant.Create().SetAppID(t.app).SetID(id).SetRole(role).
		OnConflict(t.conflictColumns([]string{"app_id", "user_id"}, []string{"role"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().AdminGrant.Query().Where(admingrant.AppIDEQ(t.app), admingrant.IDEQ(id)).Exist(t.ctx)
	})
}

func (t *tx) CountOwners() (int, error) {
	n, e := t.entities().AdminGrant.Query().
		Where(admingrant.AppIDEQ(t.app), admingrant.RoleEQ("owner"), func(s *entsql.Selector) {
			s.
				Where(t.activeAdminUser(s))
		}).Count(t.ctx)
	return n, classify(e)
}

func (t *tx) LockOwners() error {
	var id string
	e := t.one("SELECT id FROM apps WHERE id=? FOR UPDATE", t.app).Scan(&id)
	return classify(e)
}
