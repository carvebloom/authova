package application

import (
	"context"
	"errors"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/carvebloom/authova/internal/secure"
)

// RequestReview does not authenticate, start a session or reactivate an account.
// The transport uses the same generic response for unknown and ineligible users.
func (s AccountsService) RequestReview(ctx context.Context, scope domain.Scope, kind, identifier, password, reason string) error {
	ctx = resource.WithApp(ctx, scope.ID())
	value, e := secure.Normalize(kind, identifier)
	if e != nil || !ValidReason(reason) {
		return domain.ErrInvalid
	}
	var u domain.User
	e = s.store.App(ctx, scope, false, func(t ports.AppTx) error {
		var err error
		u, err = t.FindUser(kind, s.deps.Digest(scope.ID(), "identifier:"+kind, value))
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
		if cur.Epoch != u.Epoch || cur.PasswordHash != u.PasswordHash || cur.Status != "disabled" || cur.Appeal != "" || cur.Email != u.Email || cur.Phone != u.Phone {
			return nil
		}
		owner, err := t.FindUser(kind, s.deps.Digest(scope.ID(), "identifier:"+kind, value))
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if owner.ID != cur.ID {
			return nil
		}
		cur.Appeal = reason
		cur.ReviewVersion++
		if err = t.PutUser(cur); err != nil {
			return err
		}
		return t.Audit(audit(s.deps, scope.ID(), cur.ID, "user.appeal", cur.ID))
	})
}
