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

type appMutationProbe struct {
	ports.PlatformTx
	app      domain.App
	trace    string
	scenario string
	event    domain.Audit
}

func (p *appMutationProbe) Platform(_ context.Context, write bool, fn func(ports.PlatformTx) error) error {
	if !write {
		return domain.ErrForbidden
	}
	if err := fn(p); err != nil {
		return err
	}
	p.trace += "commit"
	if p.scenario == "commit" {
		return domain.ErrUnavailable
	}
	return nil
}
func (p *appMutationProbe) Operator(id string, lock bool) (domain.Operator, error) {
	if !lock {
		return domain.Operator{}, domain.ErrConflict
	}
	p.trace += "actor/"
	return domain.Operator{ID: id, Status: "active", Role: "owner"}, nil
}
func (p *appMutationProbe) ManagementSession(string) (domain.ManagementSession, error) {
	p.trace += "session/"
	return domain.ManagementSession{OperatorID: "owner", Expires: 101, MFATime: 100, Revoked: p.scenario == "revoked"}, nil
}
func (p *appMutationProbe) App(id string, lock bool) (domain.App, error) {
	if !lock || id != p.app.ID {
		return domain.App{}, domain.ErrNotFound
	}
	p.trace += "app/"
	if p.scenario == "missing" {
		return domain.App{}, domain.ErrNotFound
	}
	return p.app, nil
}
func (p *appMutationProbe) PutApp(a domain.App) error {
	p.trace += "put/"
	if p.scenario == "conflict" {
		return domain.ErrConflict
	}
	p.app = a
	return nil
}
func (p *appMutationProbe) Audit(a domain.Audit) error {
	p.trace += "audit/"
	p.event = a
	if p.scenario == "audit" {
		return domain.ErrUnavailable
	}
	return nil
}

func TestPlatformAppMutationBoundary(t *testing.T) {
	vault, err := secure.NewVault(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, trace string
		want        error
	}{
		{"success", "actor/session/app/put/audit/commit", nil},
		{"revoked", "actor/session/", domain.ErrUnauthenticated},
		{"missing", "actor/session/app/", domain.ErrNotFound},
		{"conflict", "actor/session/app/put/", domain.ErrConflict},
		{"quarantine", "actor/session/app/", domain.ErrConflict},
		{"audit", "actor/session/app/put/audit/", domain.ErrUnavailable},
		{"commit", "actor/session/app/put/audit/commit", domain.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &appMutationProbe{app: domain.App{ID: "app", Status: "active", Version: 4}, scenario: tc.name}
			if tc.name == "quarantine" {
				p.app.Status = domain.Quarantined
			}
			s := PlatformService{store: p, vault: vault, deps: &Service{now: func() time.Time { return time.Unix(100, 0) }}}
			got, err := s.SetAppStatus(t.Context(), "opaque", "owner", "app", "suspended", "maintenance")
			if !errors.Is(err, tc.want) || p.trace != tc.trace {
				t.Fatalf("err=%v order=%s", err, p.trace)
			}
			if err != nil {
				if got.ID != "" {
					t.Fatal("uncommitted app returned")
				}
				return
			}
			if got.Status != "suspended" || got.Version != 5 || p.event.ActorID != "owner" || p.event.AppID != "" || p.event.SubjectID != got.ID || p.event.Action != "app.suspend" || p.event.Reason != "maintenance" {
				t.Fatal("wrong transition or audit scope")
			}
		})
	}
}

func TestAppPatchPreconditions(t *testing.T) {
	a := domain.App{Version: 7, Name: "old", RequireMFA: true}
	for _, tc := range []struct {
		patch AppPatch
		want  error
	}{
		{AppPatch{Version: 6, Name: new("new")}, domain.ErrConflict},
		{AppPatch{Version: 7, Slug: new("different")}, domain.ErrInvalid},
		{AppPatch{Version: 7, Name: new("  ")}, domain.ErrInvalid},
	} {
		if !errors.Is(tc.patch.apply(&a), tc.want) || a.Name != "old" || !a.RequireMFA {
			t.Fatal("invalid patch modified app")
		}
	}
	if err := (AppPatch{Version: 7, Name: new("new")}).apply(&a); err != nil || a.Name != "new" || !a.RequireMFA {
		t.Fatal("rename must preserve MFA")
	}
	if err := (AppPatch{Version: 7, RequireMFA: new(false)}).apply(&a); err != nil || a.RequireMFA || a.Name != "new" {
		t.Fatal("omission and explicit false must differ")
	}
}
