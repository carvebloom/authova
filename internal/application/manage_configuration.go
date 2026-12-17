package application

import "github.com/carvebloom/authova/internal/domain"

type clientEditor interface {
	AgentByClient(string) (domain.Agent, error)
	LockClient(string) (domain.Client, error)
	PutClient(domain.Client) error
	Audit(domain.Audit) error
}
type ClientPatch struct {
	Name          *string   `json:"name"`
	Status        *string   `json:"status"`
	ConfigVersion int64     `json:"config_version"`
	Redirects     *[]string `json:"redirect_uris"`
	Scopes        *[]string `json:"allowed_scopes"`
	Audiences     *[]string `json:"allowed_audiences"`
	Introspection *[]string `json:"allowed_introspection_audiences"`
	Grants        *[]string `json:"grant_types"`
}

func (s *Service) UpdateClient(t clientEditor, actor domain.Operator, app, clientID string, in ClientPatch) (domain.Client, error) {
	agent, err := agentClientManagement(t, actor, clientID)
	if err != nil {
		return domain.Client{}, err
	}
	c, e := t.LockClient(clientID)
	if e != nil {
		return c, e
	}
	if c.System {
		return c, domain.ErrForbidden
	}

	if in.ConfigVersion != c.Version {
		return c, domain.ErrConflict
	}
	if in.Name != nil {
		if *in.Name == "" || len(*in.Name) > 200 {
			return c, domain.ErrInvalid
		}
		c.Name = *in.Name
	}
	if in.Status != nil {
		if *in.Status != "active" && *in.Status != "disabled" {
			return c, domain.ErrInvalid
		}
		c.Status = *in.Status
	}
	if in.Redirects != nil {
		c.RedirectURIs = *in.Redirects
	}
	if in.Scopes != nil {
		c.Scopes = *in.Scopes
	}
	if in.Audiences != nil {
		c.Audiences = *in.Audiences
	}
	if in.Introspection != nil {
		c.IntrospectionAudiences = *in.Introspection
	}
	if in.Grants != nil {
		c.Grants = *in.Grants
	}
	if agent != nil && !agentClientWithinCeiling(*agent, c) {
		return c, domain.ErrForbidden
	}
	if !s.ValidateClient(c) {
		return c, domain.ErrInvalid
	}

	c.Version++
	if e = t.PutClient(c); e != nil {
		return c, e
	}
	return c, t.Audit(audit(app, actor.ID, "client.update", c.ClientID))
}
