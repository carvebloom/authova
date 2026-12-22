package sqlstore

import (
	"encoding/json"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent/app"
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
		SetName(a.Name).SetRequireMfa(int8(boolInt(a.RequireMFA))).SetConfigVersion(a.Version).
		SetAuthenticationPolicy(string(policy)).SetKeyEpoch(a.KeyEpoch).SetResourceLimits(string(resources)).SetStatus(a.Status).Save(t.ctx)
	if e != nil {
		return classify(e)
	}

	if n != 1 {
		return domain.ErrConflict
	}
	return nil
}
