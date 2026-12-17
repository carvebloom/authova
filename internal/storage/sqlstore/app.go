package sqlstore

import (
	"encoding/json"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/app"
	"github.com/carvebloom/authova/internal/ent/connection"
	"github.com/carvebloom/authova/internal/ent/externalidentity"
	"github.com/carvebloom/authova/internal/ent/oauthclient"
	"github.com/carvebloom/authova/internal/ent/signingkey"
	"time"
)

func (t *tx) App() (domain.App, error) { return (&platformTx{t}).App(t.app, false) }
func (t *tx) UpdateAppConfig(a domain.App) error {
	if !t.write || a.ID != t.app {
		return domain.ErrForbidden
	}
	policy, e := encodePolicy(a)
	if e != nil {
		return e
	}
	resources, e := json.Marshal(a.ResourceLimits())
	if e != nil {
		return e
	}
	n, e := t.entities().App.Update().Where(app.IDEQ(t.app), app.ConfigVersionEQ(a.Version-1)).
		SetName(a.Name).SetRequireMfa(int16(boolInt(a.RequireMFA))).SetConfigVersion(a.Version).
		SetAuthenticationPolicy(string(policy)).SetKeyEpoch(a.KeyEpoch).SetResourceLimits(string(resources)).SetStatus(a.Status).Save(t.ctx)
	if e != nil {
		return classify(e)
	}

	if n != 1 {
		return domain.ErrConflict
	}
	return nil
}
func (t *tx) Client(id string) (domain.Client, error) {
	return t.readClient(id, false)
}

func (t *tx) LockClient(id string) (domain.Client, error) {
	return t.readClient(id, true)
}

func (t *tx) readClient(id string, lock bool) (domain.Client, error) {
	q := t.entities().OAuthClient.Query().Where(oauthclient.AppIDEQ(t.app), oauthclient.ClientIDEQ(id))
	if lock {
		if !t.write {
			return domain.Client{}, domain.ErrForbidden
		}
		q.ForUpdate()
	}
	row, err := q.Only(t.ctx)
	if err != nil {
		return domain.Client{}, classify(err)
	}
	return t.decodeClient(row)
}

func (t *tx) decodeClient(row *ent.OAuthClient) (domain.Client, error) {
	var c domain.Client
	if err := t.open("client", row.Payload, &c); err != nil {
		return domain.Client{}, err
	}
	if row.AppID != t.app || c.AppID != t.app || c.ID == "" || c.ID != row.ID || c.ClientID == "" || c.ClientID != row.ClientID || c.Status != row.Status || c.Kind != row.Kind {
		return domain.Client{}, domain.ErrUnavailable
	}
	return c, nil
}

func (t *tx) Clients(after string, n int) ([]domain.Client, error) {
	rows, e := t.entities().OAuthClient.Query().Where(oauthclient.AppIDEQ(t.app), oauthclient.IDGT(after)).Order(ent.Asc(oauthclient.FieldID)).Limit(n).All(t.ctx)
	if e != nil {
		return nil, classify(e)
	}
	out := make([]domain.Client, 0, len(rows))
	for _, row := range rows {
		c, err := t.decodeClient(row)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
func (t *tx) PutClient(c domain.Client) error {
	if c.AppID != t.app {
		return domain.ErrForbidden
	}
	b, e := t.seal("client", c)
	if e != nil {
		return e
	}
	q := t.entities().OAuthClient.Create().SetAppID(t.app).SetID(c.ID).SetClientID(c.ClientID).SetStatus(c.Status).SetPayload(b).SetKind(c.Kind).SetIntrospectionCount(len(c.IntrospectionAudiences)).OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"status", "payload", "kind", "introspection_count"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().OAuthClient.Query().Where(oauthclient.AppIDEQ(t.app), oauthclient.IDEQ(c.ID)).Exist(t.ctx)
	})
}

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
	q := t.entities().Connection.Create().SetAppID(t.app).SetID(c.ID).SetPayload(b).OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"payload"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().Connection.Query().Where(connection.AppIDEQ(t.app), connection.IDEQ(c.ID)).Exist(t.ctx)
	})
}
func (t *tx) ExternalUser(connection, subject string) (string, error) {
	row, e := t.entities().ExternalIdentity.Query().Where(externalidentity.AppIDEQ(t.app), externalidentity.ConnectionIDEQ(connection), externalidentity.IDEQ(subject)).Only(t.ctx)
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

func (t *tx) Keys() ([]domain.SigningKey, error) { return t.signingKeys(false) }

// VerificationKeys excludes expired and revoked history before decryption.
func (t *tx) VerificationKeys() ([]domain.SigningKey, error) { return t.signingKeys(true) }

func (t *tx) signingKeys(verification bool) ([]domain.SigningKey, error) {
	q := t.entities().SigningKey.Query().Where(signingkey.AppIDEQ(t.app)).Order(ent.Desc(signingkey.FieldID))
	if verification {
		q.Where(signingkey.RevokedAtEQ(0), signingkey.Or(signingkey.CurrentKeyEQ(1), signingkey.RetireAtGT(time.Now().Unix())))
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
	q := t.entities().SigningKey.Create().SetAppID(t.app).SetID(k.ID).SetCurrentKey(int16(boolInt(k.Current))).SetRetireAt(k.Retire).SetRevokedAt(k.RevokedAt).SetPayload(b).OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"current_key", "retire_at", "revoked_at", "payload"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().SigningKey.Query().Where(signingkey.AppIDEQ(t.app), signingkey.IDEQ(k.ID)).Exist(t.ctx)
	})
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
