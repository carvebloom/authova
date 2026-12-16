package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/federation"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

type federationFixture struct {
	ports.Store
	tx   federationTx
	open bool
}

func (f *federationFixture) App(_ context.Context, scope domain.Scope, write bool, fn func(ports.AppTx) error) error {
	if f.open || !write || scope.ID() != "app" {
		return domain.ErrInvalid
	}
	f.open = true
	defer func() { f.open = false }()
	tx := f.tx
	if err := fn(&tx); err != nil {
		return err
	}
	f.tx = tx
	return nil
}

type federationTx struct {
	ports.AppTx
	flow       domain.Flow
	connection domain.Connection
	audits     int
}

func (f *federationTx) App() (domain.App, error) { return domain.App{ID: "app", Status: "active"}, nil }
func (f *federationTx) Client(string) (domain.Client, error) {
	return domain.Client{Status: "active"}, nil
}
func (f *federationTx) Flow(id string, lock bool) (domain.Flow, error) {
	if !lock || id != f.flow.ID {
		return domain.Flow{}, domain.ErrInvalid
	}
	return f.flow, nil
}
func (f *federationTx) PutFlow(flow domain.Flow) error                    { f.flow = flow; return nil }
func (f *federationTx) Connection(string) (domain.Connection, error)      { return f.connection, nil }
func (f *federationTx) ShareConnection(string) (domain.Connection, error) { return f.connection, nil }
func (f *federationTx) ExternalUser(string, string) (string, error)       { return "member", nil }
func (f *federationTx) User(id string, lock bool) (domain.User, error) {
	if !lock || id != "member" {
		return domain.User{}, domain.ErrInvalid
	}
	return domain.User{ID: id, Status: "active", Epoch: 3}, nil
}
func (f *federationTx) Audit(event domain.Audit) error {
	if event.Action != "user.federation" || event.ActorID != "member" {
		return domain.ErrInvalid
	}
	f.audits++
	return nil
}

func TestFederatedLoginConsumesOnceAndRechecksConnection(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"success", nil}, {"changed", domain.ErrForbidden}, {"upstream", domain.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, err := domain.AppScope("app")
			if err != nil {
				t.Fatal(err)
			}
			vault, err := secure.NewVault(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			f := &federationFixture{}
			service := &Service{Store: f, Vault: vault, now: func() time.Time { return time.Unix(900, 0) }}
			f.tx.flow = domain.Flow{ID: "flow", Step: domain.StepChoose, ClientID: "client", Expires: 1000, CookieDigest: service.Digest("app", "flow-cookie", "cookie")}
			f.tx.connection = domain.Connection{ID: "connection", Status: "active", Version: 1}
			login := service.Authentication()
			if err := login.BeginFederation(t.Context(), scope, "flow", "state", "nonce", "verifier", f.tx.connection); err != nil {
				t.Fatal(err)
			}
			calls := 0
			upstream := func(c domain.Connection, nonce, verifier string) (federation.Identity, error) {
				calls++
				if f.open || c.Version != 1 || nonce != "nonce" || verifier != "verifier" {
					t.Fatal("unexpected upstream state")
				}
				switch tc.name {
				case "changed":
					f.tx.connection.Version++
				case "upstream":
					return federation.Identity{}, domain.ErrUnavailable
				}
				return federation.Identity{Subject: "subject"}, nil
			}
			if _, _, err = login.FinishFederation(t.Context(), scope, "flow", "cookie", "wrong", upstream); !errors.Is(err, domain.ErrForbidden) || calls != 0 {
				t.Fatal("bad state consumed")
			}
			subject, client, err := login.FinishFederation(t.Context(), scope, "flow", "cookie", "state", upstream)
			if !errors.Is(err, tc.want) {
				t.Fatalf("unexpected callback outcome %v", err)
			}
			if tc.want == nil {
				if subject != "member" || client != "client" || f.tx.audits != 1 || f.tx.flow.Step != domain.StepConsent {
					t.Fatal("missing grant facts")
				}
			} else if f.tx.audits != 0 || f.tx.flow.UserID != "" {
				t.Fatal("failed login committed")
			}
			if _, _, err = login.FinishFederation(t.Context(), scope, "flow", "cookie", "state", upstream); !errors.Is(err, domain.ErrForbidden) || calls != 1 {
				t.Fatal("state reused")
			}
		})
	}
}
