package protocol

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func TestRefreshLockIsTransactionBound(t *testing.T) {
	ctx := WithTransaction(t.Context(), nil, domain.App{ID: "app"}, "client", "")
	other := WithTransaction(t.Context(), nil, domain.App{ID: "app"}, "client", "")
	r := RefreshRequest{Value: Request{ClientID: "client", FamilyID: "family"}, owner: req(ctx), locked: domain.Refresh{ClientID: "client", FamilyID: "family", Digest: "digest"}}
	if _, err := r.takeLocked(other, "digest"); err == nil {
		t.Fatal("cross transaction")
	}
	if _, err := r.takeLocked(ctx, "other"); err == nil {
		t.Fatal("wrong token")
	}
	if _, err := r.takeLocked(ctx, "digest"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.takeLocked(ctx, "digest"); err == nil {
		t.Fatal("double consumption")
	}
}

type refreshOrder struct {
	ports.AppTx
	calls []string
	row   domain.Refresh
}

func (r *refreshOrder) Refresh(digest string, locked bool) (domain.Refresh, error) {
	if digest != r.row.Digest {
		return domain.Refresh{}, domain.ErrNotFound
	}
	if locked {
		r.calls = append(r.calls, "locked")
	} else {
		r.calls = append(r.calls, "lookup")
	}
	return r.row, nil
}
func (r *refreshOrder) LockFamily(family string) (bool, error) {
	r.calls = append(r.calls, "family")
	return family != r.row.FamilyID, nil
}
func (r *refreshOrder) App() (domain.App, error) {
	r.calls = append(r.calls, "policy")
	return domain.App{Status: "disabled"}, nil
}
func TestRefreshLookupOrder(t *testing.T) {
	vault, err := secure.NewVault(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := Storage{Service: &application.Service{Vault: vault}}
	tx := &refreshOrder{row: domain.Refresh{Digest: s.Service.Digest("app", "refresh", "input"), FamilyID: "family", ClientID: "rp", Data: []byte(`{"FamilyID":"family","ClientID":"rp"}`), Expires: time.Now().Unix() + 60}}
	ctx := WithTransaction(t.Context(), tx, domain.App{ID: "app"}, "rp", "")
	r, err := s.TokenRequestByRefreshToken(ctx, "input")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.CreateAccessAndRefreshTokens(ctx, r, ""); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatal("refresh became a new family")
	}
	// A disabled app must still be rechecked, without consuming the credential.
	if _, _, _, err = s.CreateAccessAndRefreshTokens(ctx, r, "input"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal(err)
	}
	if !slices.Equal(tx.calls, []string{"lookup", "family", "locked", "policy"}) {
		t.Fatal(tx.calls)
	}
}
