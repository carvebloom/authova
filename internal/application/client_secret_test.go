package application

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func TestClientSecretCurrentPreviousExpiryAndScope(t *testing.T) {
	vault, e := secure.NewVault(bytes.Repeat([]byte{1}, 32))
	if e != nil {
		t.Fatal(e)
	}
	s := &Service{Vault: vault}
	c := domain.Client{Kind: "confidential", SecretDigest: s.Digest("app1", "client-secret", "current"), PreviousSecretDigest: s.Digest("app1", "client-secret", "previous"), PreviousSecretExpires: time.Now().Add(time.Minute).Unix()}
	if !s.Clients().ClientSecretMatches("app1", c, "current") || !s.Clients().ClientSecretMatches("app1", c, "previous") {
		t.Fatal("overlap rejected")
	}
	if s.Clients().ClientSecretMatches("app2", c, "current") || s.Clients().ClientSecretMatches("app1", c, "") || s.Clients().ClientSecretMatches("app1", c, "incorrect") {
		t.Fatal("cross-app/empty/incorrect accepted")
	}
	c.PreviousSecretExpires = time.Now().Unix()
	if s.Clients().ClientSecretMatches("app1", c, "previous") || !s.Clients().ClientSecretMatches("app1", c, "current") {
		t.Fatal("expiry boundary incorrect")
	}
	c.Kind = "public"
	if s.Clients().ClientSecretMatches("app1", c, "current") {
		t.Fatal("public client authenticated with secret")
	}
}

type clientCommitFailure struct {
	*Service
	writes, audits int
}
type clientWriteTx struct {
	ports.AppTx
	owner *clientCommitFailure
}

func (t clientWriteTx) PutClient(c domain.Client) error {
	if c.SecretDigest == "" {
		return domain.ErrInvalid
	}
	t.owner.writes++
	return nil
}
func (t clientWriteTx) Audit(domain.Audit) error { t.owner.audits++; return nil }
func (f *clientCommitFailure) AppManage(_ context.Context, _ string, _ domain.Scope, access ManagementAccess, fn func(ports.AppTx, domain.Operator) error) error {
	if access != (ManagementAccess{Write: true}) {
		return domain.ErrInvalid
	}
	if err := fn(clientWriteTx{owner: f}, domain.Operator{ID: "operator"}); err != nil {
		return err
	}
	return domain.ErrUnavailable
}

func TestCreateClientWithholdsSecretOnCommitFailure(t *testing.T) {
	vault, err := secure.NewVault(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	f := &clientCommitFailure{Service: &Service{Vault: vault}}
	scope, err := domain.AppScope("app")
	if err != nil {
		t.Fatal(err)
	}
	input := domain.Client{Name: "service", Kind: "confidential", Grants: []string{"client_credentials"}, Scopes: []string{"read"}, Audiences: []string{"urn:test:service"}}
	got, secret, err := (ClientsService{deps: f}).CreateClient(t.Context(), "fixture", scope, input, "")
	if !errors.Is(err, domain.ErrUnavailable) || secret != "" || got.ClientID != "" || got.SecretDigest != "" || f.writes != 1 || f.audits != 1 {
		t.Fatal("unconfirmed transaction returned credentials or changed write sequence")
	}
}
