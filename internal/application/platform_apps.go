package application

import (
	"context"
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// ManagedApp resolves a target only after operator authentication. Preserve
// the same not-found response for unknown and out-of-scope applications.
func (s PlatformService) ManagedApp(ctx context.Context, actor domain.Operator, id string) (app domain.App, err error) {
	if len(id) != 36 || actor.AppID != "" && actor.AppID != id {
		return app, domain.ErrNotFound
	}
	err = s.store.Platform(ctx, false, func(tx ports.PlatformTx) error {
		var e error
		app, e = tx.App(id, false)
		return e
	})
	return
}

func (s PlatformService) ListApps(ctx context.Context, actor domain.Operator, cursor string, limit int) (domain.Page[domain.App], error) {
	if actor.AppID != "" {
		a, err := s.ManagedApp(ctx, actor, actor.AppID)
		if err != nil {
			return domain.Page[domain.App]{}, err
		}
		return domain.Page[domain.App]{Items: []domain.App{a}}, nil
	}
	var rows []domain.App
	err := s.store.Platform(ctx, false, func(tx ports.PlatformTx) error {
		var e error
		rows, e = tx.Apps(cursor, limit+1)
		return e
	})
	return domain.PageFromRows(rows, limit, func(a domain.App) string { return a.ID }), err
}

// AppPatch keeps omitted settings distinct from an explicit false.
type AppPatch struct {
	Version    int64
	Name, Slug *string
	RequireMFA *bool
}

func (p AppPatch) apply(a *domain.App) error {
	if p.Version != a.Version {
		return domain.ErrConflict
	}
	if p.Slug != nil {
		return domain.ErrInvalid
	}
	if p.Name != nil {
		if strings.TrimSpace(*p.Name) == "" || len(*p.Name) > 200 {
			return domain.ErrInvalid
		}
		a.Name = *p.Name
	}
	if p.RequireMFA != nil {
		a.RequireMFA = *p.RequireMFA
	}
	return nil
}

func (s *Service) UpdateApp(ctx context.Context, token string, actor domain.Operator, scope domain.Scope, patch AppPatch) (domain.App, error) {
	if actor.AppID == "" {
		return s.Platform().changeApp(ctx, token, actor.ID, scope.ID(), "app.update", "", patch.apply)
	}
	if actor.AppID != scope.ID() {
		return domain.App{}, domain.ErrNotFound
	}
	var app domain.App
	err := s.AppManage(ctx, token, scope, ManagementAccess{Write: true}, func(tx ports.AppTx, current domain.Operator) error {
		if current.Role != "owner" || current.ID != actor.ID || current.AppID != scope.ID() {
			return domain.ErrForbidden
		}
		var err error
		app, err = tx.App()
		if err != nil {
			return err
		}
		if err = patch.apply(&app); err != nil {
			return err
		}
		app.Version++
		if err = tx.UpdateAppConfig(app); err != nil {
			return err
		}
		return tx.Audit(audit(s, app.ID, current.ID, "app.update", app.ID))
	})
	if err != nil {
		return domain.App{}, err
	}
	return app, nil
}

func (s PlatformService) SetAppStatus(ctx context.Context, token, actorID, id, status, reason string) (domain.App, error) {
	if !ValidReason(reason) {
		return domain.App{}, domain.ErrInvalid
	}
	var action string
	switch status {
	case "active":
		action = "app.resume"
	case "suspended":
		action = "app.suspend"
	default:
		return domain.App{}, domain.ErrInvalid
	}
	return s.changeApp(ctx, token, actorID, id, action, reason, func(app *domain.App) error {
		if app.Status == domain.Quarantined {
			return domain.ErrConflict
		}
		app.Status = status
		return nil
	})
}

// Lock the current writer before the app. Persist the transition and its
// platform-scoped audit together, and expose a result only after commit.
func (s PlatformService) changeApp(ctx context.Context, token, actorID, id, action, reason string, apply func(*domain.App) error) (domain.App, error) {
	var app domain.App
	err := s.store.Platform(ctx, true, func(tx ports.PlatformTx) error {
		actor, err := s.RequireWriter(tx, token, actorID)
		if err != nil {
			return err
		}
		app, err = tx.App(id, true)
		if err != nil {
			return err
		}
		if err = apply(&app); err != nil {
			return err
		}
		app.Version++
		if err = tx.PutApp(app); err != nil {
			return err
		}
		return tx.Audit(audit(s.deps, "", actor.ID, action, id, reason))
	})
	if err != nil {
		return domain.App{}, err
	}
	return app, nil
}
