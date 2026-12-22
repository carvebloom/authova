package application

import (
	"context"
	"log/slog"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func (s AccountsService) RunBanExpiry(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := s.expireBans(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("scheduled ban expiry incomplete")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s AccountsService) expireBans(ctx context.Context) error {
	cursor := ""
	var failure error
	for {
		var apps []domain.App
		if err := s.store.Platform(ctx, false, func(p ports.PlatformTx) error { var e error; apps, e = p.Apps(cursor, 50); return e }); err != nil {
			return err
		}
		for _, a := range apps {
			cursor = a.ID
			if a.Status != "active" {
				continue
			}
			scope, e := domain.AppScope(a.ID)
			if e != nil {
				return e
			}
			if e = s.expireApp(ctx, scope); e != nil {
				failure = e
			}
		}
		if len(apps) < 50 {
			return failure
		}
	}
}
func (s AccountsService) expireApp(ctx context.Context, scope domain.Scope) error {
	after := ""
	var until int64
	cutoff := s.deps.Now().Unix()
	for {
		var users []ports.ExpiringBan
		err := s.store.App(ctx, scope, false, func(t ports.AppTx) error {
			var e error
			users, e = t.ExpiringBans(until, after, cutoff, 100)
			return e
		})
		if err != nil {
			return err
		}
		for _, u := range users {
			until, after = u.BanUntil, u.ID
			if u.BanUntil == 0 || u.BanUntil > s.deps.Now().Unix() {
				continue
			}
			err = s.store.App(ctx, scope, true, func(t ports.AppTx) error {
				if e := t.LockOwners(); e != nil {
					return e
				}
				cur, e := t.User(u.ID, true)
				if e != nil {
					return e
				}
				if cur.Status != "disabled" || cur.Epoch != u.Epoch || cur.BanUntil != u.BanUntil || cur.BanUntil > s.deps.Now().Unix() {
					return nil
				}
				_, e = enableLocked(s.deps, t, "ban-expiry", scope.ID(), cur, cur.Epoch, "scheduled ban expired")
				return e
			})
			if err != nil {
				return err
			}
		}
		if len(users) < 100 {
			return nil
		}
	}
}
