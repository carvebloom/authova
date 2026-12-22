package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/connection"
	"github.com/carvebloom/authova/internal/ent/externalidentity"
)

// ConnectionCount checks the app quota without loading provider credentials.
// Writers serialize the check and insertion under the app row lock.
func (t *tx) ConnectionCount() (int, error) {
	n, err := t.entities().Connection.Query().Where(connection.AppIDEQ(t.app)).Count(t.ctx)
	return n, classify(err)
}

func (t *tx) Connections() ([]domain.Connection, error) {
	return t.ConnectionPage("", domain.MaxConnectionsPerApp)
}
func (t *tx) ConnectionPage(after string, limit int) ([]domain.Connection, error) {
	if limit < 1 || limit > 101 {
		return nil, domain.ErrInvalid
	}
	rows, e := t.entities().Connection.Query().Where(connection.AppIDEQ(t.app), connection.IDGT(after)).Order(ent.Asc(connection.FieldID)).Limit(limit).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.Connection, 0, len(rows))
	for _, row := range rows {
		c, err := t.decodeConnection(row.ID, row.Payload)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (t *tx) Connection(id string) (domain.Connection, error) { return t.readConnection(id, "") }

func (t *tx) LockConnection(id string) (domain.Connection, error) {
	return t.readConnection(id, "update")
}

func (t *tx) ShareConnection(id string) (domain.Connection, error) {
	return t.readConnection(id, "share")
}
func (t *tx) readConnection(id, lock string) (domain.Connection, error) {
	var out domain.Connection
	if lock != "" && !t.write {
		return out, domain.ErrForbidden
	}
	q := t.entities().Connection.Query().Where(connection.AppIDEQ(t.app), connection.IDEQ(id))
	if lock == "update" {
		q.ForUpdate()
	}
	if lock == "share" {
		q.ForShare()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return out, classify(e)
	}
	return t.decodeConnection(row.ID, row.Payload)
}

func (t *tx) decodeConnection(id string, payload []byte) (domain.Connection, error) {
	var c domain.Connection
	if err := t.open("connection", payload, &c); err != nil {
		return domain.Connection{}, err
	}
	// The vault binds app and record kind. Verify the row identity separately.
	if id == "" || c.ID != id {
		return domain.Connection{}, domain.ErrUnavailable
	}
	normalizeConnection(&c)
	return c, nil
}

func normalizeConnection(c *domain.Connection) {
	if c.ProviderType == "" {
		c.ProviderType = "oidc"
	}
	if c.Version == 0 {
		c.Version = 1
	}
}
func (t *tx) PutConnection(c domain.Connection) error {
	b, e := t.seal("connection", c)
	if e != nil {
		return e
	}
	q := t.entities().Connection.Create().SetAppID(t.app).SetID(c.ID).
		SetPayload(b).
		OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"payload"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().Connection.Query().Where(connection.AppIDEQ(t.app), connection.IDEQ(c.ID)).Exist(t.ctx)
	})
}
func (t *tx) ExternalUser(connection, subject string) (string, error) {
	row, e := t.entities().ExternalIdentity.Query().
		Where(externalidentity.AppIDEQ(t.app), externalidentity.ConnectionIDEQ(connection), externalidentity.IDEQ(subject)).Only(t.ctx)
	if e != nil {
		return "", classify(e)
	}
	return row.UserID, nil
}

func (t *tx) BindExternal(connection, subject, user string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, e := t.entities().ExternalIdentity.Create().SetAppID(t.app).SetConnectionID(connection).SetID(subject).SetUserID(user).Save(t.ctx)
	return classify(e)
}

// HasActiveConnection reads only the user's remaining providers, in this App.
// Status lives in the encrypted payload. Verify row identity before using it.
func (t *tx) HasActiveConnection(ids []string) (bool, error) {
	if len(ids) == 0 || len(ids) > domain.MaxConnectionsPerApp {
		return false, domain.ErrInvalid
	}
	rows, err := t.entities().Connection.Query().Where(connection.AppIDEQ(t.app), connection.IDIn(ids...)).All(t.ctx)
	if err != nil {
		return false, classify(err)
	}
	if len(rows) != len(ids) {
		return false, domain.ErrNotFound
	}
	active := false
	for _, row := range rows {
		c, err := t.decodeConnection(row.ID, row.Payload)
		if err != nil {
			return false, err
		}
		active = active || c.Status == "active"
	}
	return active, nil
}
