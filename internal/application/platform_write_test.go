package application

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
)

// Invalidate the admitted proof just before the actual write transaction.
// The target and audit must stay untouched even though the owner is still active.
func TestPlatformRoleWriteRechecksSession(t *testing.T) {
	now := time.Unix(1800000000, 0)
	vault, err := secure.NewVault(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	digest := vault.Digest("management-token", "synthetic")
	for name, invalidate := range map[string]func(*domain.ManagementSession){
		"logout":      func(m *domain.ManagementSession) { m.Revoked = true },
		"expiry":      func(m *domain.ManagementSession) { m.Expires = now.Unix() },
		"stale MFA":   func(m *domain.ManagementSession) { m.MFATime = now.Add(-10*time.Minute - time.Second).Unix() },
		"wrong actor": func(m *domain.ManagementSession) { m.OperatorID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			store := &passwordStore{operators: map[string]domain.Operator{
				"owner":  {ID: "owner", Role: "owner", Status: "active"},
				"target": {ID: "target", Role: "admin", Status: "active"},
			}, sessions: map[string]domain.ManagementSession{digest: {OperatorID: "owner", Expires: now.Add(time.Hour).Unix(), MFATime: now.Unix()}}}
			store.beforeWrite = func() { m := store.sessions[digest]; invalidate(&m); store.sessions[digest] = m }
			service := &Service{Store: store, Vault: vault, now: func() time.Time { return now }}
			err := service.Platform().SetOperator(context.Background(), "synthetic", "target", "auditor", "active", "scheduled review")
			if !errors.Is(err, domain.ErrUnauthenticated) || store.operators["target"].Role != "admin" || len(store.audits) != 0 {
				t.Errorf("invalidated proof reached role write: %v", err)
			}
		})
	}
}

func (t *passwordTx) CountOperatorOwners() (int, error) {
	count := 0
	for _, o := range t.store.operators {
		if o.Role == "owner" && o.Status == "active" {
			count++
		}
	}
	return count, nil
}

func TestAppSecurityPolicy(t *testing.T) {
	for _, tc := range []struct {
		app, role string
		allowed   bool
	}{
		{"", "owner", true}, {"", "admin", true}, {"", "auditor", false}, {"", "unknown", false},
		{"app", "owner", true}, {"app", "admin", false}, {"app", "auditor", false}, {"app", "unknown", false},
	} {
		actor := domain.Operator{AppID: tc.app, Role: tc.role, Status: "active"}
		if CanManageAppSecurity(actor) != tc.allowed {
			t.Errorf("unexpected active decision for %q %q", tc.app, tc.role)
		}
		actor.Status = "disabled"
		if CanManageAppSecurity(actor) {
			t.Fatal("disabled operator authorized")
		}
	}
}
