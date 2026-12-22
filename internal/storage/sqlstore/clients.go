package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/oauthclient"
	"github.com/carvebloom/authova/internal/ports"
)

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
	c.OrganizationID = row.OrganizationID
	return c, nil
}

func (t *tx) Clients(after string, n int) ([]domain.Client, error) {
	return t.clientPage(after, n, false)
}

func (t *tx) RecoveryClients(after string, n int) ([]domain.Client, error) {
	if !t.write || t.app == "" {
		return nil, domain.ErrForbidden
	}
	if n < 1 || n > ports.MaxRecoveryPage {
		return nil, domain.ErrInvalid
	}
	return t.clientPage(after, n, true)
}

func (t *tx) clientPage(after string, n int, lock bool) ([]domain.Client, error) {
	q := t.entities().OAuthClient.Query().
		Where(oauthclient.AppIDEQ(t.app), oauthclient.IDGT(after)).
		Order(ent.Asc(oauthclient.FieldID)).Limit(n)
	if lock {
		q.ForUpdate()
	}
	rows, e := q.All(t.ctx)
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
	q := t.entities().OAuthClient.Create().SetAppID(t.app).SetID(c.ID).
		SetClientID(c.ClientID).
		SetStatus(c.Status).
		SetPayload(b).SetKind(c.Kind).SetIntrospectionCount(len(c.IntrospectionAudiences)).
		OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"status", "payload", "kind", "introspection_count"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().OAuthClient.Query().Where(oauthclient.AppIDEQ(t.app), oauthclient.IDEQ(c.ID)).Exist(t.ctx)
	})
}
