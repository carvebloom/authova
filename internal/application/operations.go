package application

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/carvebloom/authova/internal/secure"
)

type deviceKey struct{}

// Only retain a coarse, self-reported device class. Never persist a raw UA.
func WithDevice(ctx context.Context, ua string) context.Context {
	device := "other"
	for _, platform := range []string{"Android", "iPhone", "iPad", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(ua, platform) {
			device = platform
			break
		}
	}
	for _, b := range []struct{ token, name string }{{"Edg/", "Edge"}, {"Firefox/", "Firefox"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, b.token) {
			device += " · " + b.name
			break
		}
	}
	return context.WithValue(ctx, deviceKey{}, device)
}

type UserTarget struct {
	ID       string `json:"id"`
	Epoch    int64  `json:"epoch"`
	Revision int64  `json:"revision"`
}
type UserCommand struct {
	Targets []UserTarget `json:"targets"`
	Action  string       `json:"action"`
	Reason  string       `json:"reason"`
	Until   int64        `json:"until"`
}

// applyUsersLocked requires the owner lock held by SubmitUsers or ChangeJob. A stale or
// ineligible target prevents the entire set (including its audits) committing.
func (s AccountsService) applyUsersLocked(t lockedUserChange, actor domain.Operator, app string, c UserCommand) error {
	if actor.Role != "owner" && actor.Role != "admin" {
		return domain.ErrForbidden
	}
	if validateCommand(c, s.deps.Now()) != nil {
		return domain.ErrInvalid
	}
	c.Targets = slices.Clone(c.Targets)
	slices.SortFunc(c.Targets, func(a, b UserTarget) int { return strings.Compare(a.ID, b.ID) })
	for i, target := range c.Targets {
		if target.ID == "" || target.Epoch < 1 || i > 0 && c.Targets[i-1].ID == target.ID {
			return domain.ErrInvalid
		}
		u, e := t.User(target.ID, true)
		if e != nil {
			return e
		}
		if u.ID == actor.ID || u.Epoch != target.Epoch || u.ReviewVersion != target.Revision || u.Status != "active" && u.Status != "disabled" {
			return domain.ErrConflict
		}
		if err := applyAccountAction(t, actor.ID, app, u, c); err != nil {
			return err
		}
	}
	return nil
}

func applyAccountAction(t lockedUserChange, actor, app string, u domain.User, c UserCommand) error {
	switch c.Action {
	case "disable":
		if err := ProtectOrganizationOwner(t, u.ID); err != nil {
			return err
		}
		return disableLocked(t, actor, app, u, c.Until, c.Reason)
	case "enable":
		_, err := enableLocked(t, actor, app, u, u.Epoch, c.Reason)
		return err
	case "flag", "clear_flag":
		if u.Risk == (c.Action == "flag") {
			return domain.ErrConflict
		}
		u.Risk = !u.Risk
	case "appeal", "reject_appeal":
		if u.Status != "disabled" || (u.Appeal == "") != (c.Action == "appeal") {
			return domain.ErrConflict
		}
		u.Appeal = ""
		if c.Action == "appeal" {
			u.Appeal = c.Reason
		}
	case "signout", "reset_password":
		if u.Status != "active" {
			return domain.ErrConflict
		}
		if c.Action == "reset_password" {
			if u.PasswordHash == "" || u.ResetRequired {
				return domain.ErrConflict
			}
			if e := ProtectOrganizationOwner(t, u.ID); e != nil {
				return e
			}
			role, err := t.AdminRole(u.ID)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if role == "owner" {
				return domain.ErrForbidden
			}
			u.ResetRequired = true
		}
		u.Epoch++
		if e := t.RevokeSessions(u.ID); e != nil {
			return e
		}
	default:
		return domain.ErrInvalid
	}
	u.ReviewVersion++
	if e := t.PutUser(u); e != nil {
		return e
	}
	return t.Audit(audit(app, actor, "user."+c.Action, u.ID, c.Reason))
}

// RequestReview does not authenticate, start a session or reactivate an account.
// The transport uses the same generic response for unknown and ineligible users.
func (s AccountsService) RequestReview(ctx context.Context, scope domain.Scope, email, password, reason string) error {
	ctx = resource.WithApp(ctx, scope.ID())
	email, e := secure.Normalize("email", email)
	if e != nil || !ValidReason(reason) {
		return domain.ErrInvalid
	}
	var u domain.User
	e = s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		var err error
		u, err = t.FindUser("email", s.deps.Digest(scope.ID(), "identifier:email", email))
		return err
	})
	if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return e
	}
	if err := s.deps.CheckPassword(ctx, password, u.PasswordHash); err != nil {
		if errors.Is(err, domain.ErrUnauthenticated) {
			return nil
		}
		return err
	}
	if u.PasswordHash == "" || u.Status != "disabled" || u.Appeal != "" {
		return nil
	}
	return s.store.App(ctx, scope, true, func(t ports.AppTx) error {
		cur, err := t.User(u.ID, true)
		if err != nil {
			return err
		}
		if cur.Epoch != u.Epoch || cur.PasswordHash != u.PasswordHash || cur.Status != "disabled" || cur.Appeal != "" || cur.Email != u.Email {
			return nil
		}
		cur.Appeal = reason
		cur.ReviewVersion++
		if err = t.PutUser(cur); err != nil {
			return err
		}
		return t.Audit(audit(scope.ID(), cur.ID, "user.appeal", cur.ID))
	})
}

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
				_, e = enableLocked(t, "ban-expiry", scope.ID(), cur, cur.Epoch, "scheduled ban expired")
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

// WithPeer stores only a masked transport peer, never a forwarded header.
type peerKey struct{}

func WithPeer(ctx context.Context, peer string) context.Context {
	ip, err := netip.ParseAddr(peer)
	if err != nil {
		return ctx
	}
	ip = ip.Unmap()
	bits := 48
	if ip.Is4() {
		bits = 24
	}
	return context.WithValue(ctx, peerKey{}, netip.PrefixFrom(ip, bits).Masked().String())
}
