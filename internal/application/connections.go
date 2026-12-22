package application

import (
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/endpoint"
	"github.com/carvebloom/authova/internal/federation"
)

type connectionWriter interface {
	PutConnection(domain.Connection) error
	Audit(domain.Audit) error
}

type connectionCreator interface {
	connectionWriter
	LockOwners() error
	ConnectionCount() (int, error)
}

type connectionEditor interface {
	connectionWriter
	LockConnection(string) (domain.Connection, error)
}

type ConnectionCreate struct {
	Name, Issuer      string
	ProviderType      string                        `json:"provider_type"`
	ClientID          string                        `json:"client_id"`
	ClientSecret      *string                       `json:"client_secret"`
	AlipayCredentials *federation.AlipayCredentials `json:"alipay_credentials"`
}

func (s ConnectionsService) Create(t connectionCreator, actor, app string, in ConnectionCreate) (c domain.Connection, err error) {
	if in.ProviderType == "" {
		in.ProviderType = "oidc"
	}
	fixed, supported := federation.FixedIssuer(in.ProviderType)
	if !supported {
		return c, domain.ErrInvalid
	}
	if fixed != "" {
		if in.Issuer != "" && in.Issuer != fixed {
			return c, domain.ErrInvalid
		}
		in.Issuer = fixed
	}
	secret, err := federation.EncodeCredentials(in.ProviderType, in.ClientID, in.ClientSecret, in.AlipayCredentials)
	if err != nil {
		return c, err
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 200 || in.ClientID == "" || len(in.ClientID) > 512 || !validConnectionIssuer(in.Issuer, s.insecure) {
		return c, domain.ErrInvalid
	}

	if e := t.LockOwners(); e != nil {
		return c, e
	}
	count, e := t.ConnectionCount()
	if e != nil {
		return c, e
	}
	if count >= domain.MaxConnectionsPerApp {
		return c, domain.ErrConflict
	}
	c = domain.Connection{ID: ID(), Name: strings.TrimSpace(in.Name), Issuer: in.Issuer, ClientID: in.ClientID, Secret: secret, Status: "active", ProviderType: in.ProviderType, Version: 1, CreatedAt: s.clock.Now().UTC()}
	if e = t.PutConnection(c); e != nil {
		return c, e
	}
	return c, t.Audit(audit(s.clock, app, actor, "connection.create", c.ID))
}

type ConnectionPatch struct {
	Name, Status      *string
	ConfigVersion     int64                         `json:"config_version"`
	Secret            *string                       `json:"client_secret"`
	Reason            string                        `json:"reason"`
	AlipayCredentials *federation.AlipayCredentials `json:"alipay_credentials"`
}

func (s ConnectionsService) Update(t connectionEditor, actor, app, connectionID string, in ConnectionPatch) (c domain.Connection, e error) {
	if strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 500 {
		return c, domain.ErrInvalid
	}
	c, e = t.LockConnection(connectionID)
	if e != nil {
		return c, e
	}
	if c.Version != in.ConfigVersion {
		return c, domain.ErrConflict
	}
	if in.Name != nil {
		if strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 200 {
			return c, domain.ErrInvalid
		}
		c.Name = strings.TrimSpace(*in.Name)
	}
	if in.Status != nil {
		if *in.Status != "active" && *in.Status != "disabled" {
			return c, domain.ErrInvalid
		}
		c.Status = *in.Status
	}
	if in.Secret != nil || in.AlipayCredentials != nil {
		secret, err := federation.EncodeCredentials(c.ProviderType, c.ClientID, in.Secret, in.AlipayCredentials)
		if err != nil {
			return c, err
		}
		c.Secret = secret
	}
	if in.Name == nil && in.Status == nil && in.Secret == nil && in.AlipayCredentials == nil {
		return c, domain.ErrInvalid
	}
	c.Version++
	if e = t.PutConnection(c); e != nil {
		return c, e
	}
	return c, t.Audit(audit(s.clock, app, actor, "connection.update", c.ID, in.Reason))
}
func validConnectionIssuer(raw string, insecure bool) bool {
	u, ok := endpoint.Parse(raw)
	return ok && (u.Scheme == "https" || (insecure && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")))
}
