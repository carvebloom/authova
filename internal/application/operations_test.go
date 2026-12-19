package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type expiryTx struct {
	ports.AppTx
	listed, current                domain.User
	revoked, audited, locks, reads int
}

func (t *expiryTx) ExpiringBans(int64, string, int64, int) ([]ports.ExpiringBan, error) {
	return []ports.ExpiringBan{{ID: t.listed.ID, Epoch: t.listed.Epoch, BanUntil: t.listed.BanUntil}}, nil
}
func (t *expiryTx) User(_ string, lock bool) (domain.User, error) {
	if lock {
		t.reads++
	}
	return t.current, nil
}
func (t *expiryTx) PutUser(u domain.User) error { t.current = u; return nil }
func (t *expiryTx) LockOwners() error           { t.locks++; return nil }
func (t *expiryTx) RevokeSessions(string) error { t.revoked++; return nil }
func (t *expiryTx) Audit(domain.Audit) error    { t.audited++; return nil }

type expiryStore struct {
	ports.Store
	t *expiryTx
}

func (s expiryStore) App(_ context.Context, _ domain.Scope, _ bool, f func(ports.AppTx) error) error {
	return f(s.t)
}
func TestTimedBanRechecksCurrentAccount(t *testing.T) {
	scope, _ := domain.AppScope(ID())
	for _, mode := range []string{"due", "later", "permanent", "replaced", "changed", "deleted", "quarantined"} {
		t.Run(mode, func(t *testing.T) {
			u := domain.User{ID: ID(), Status: "disabled", Epoch: 4, BanUntil: 100, Appeal: "pending"}
			if mode == "later" {
				u.BanUntil = 101
			}
			if mode == "permanent" {
				u.BanUntil = 0
			}
			tx := &expiryTx{listed: u, current: u}
			switch mode {
			case "replaced":
				tx.current.Epoch++
			case "changed":
				tx.current.BanUntil = 150
			case "deleted", "quarantined":
				tx.current.Status = mode
			}
			before := tx.current
			s := Service{Store: expiryStore{t: tx}, now: func() time.Time { return time.Unix(100, 0) }}
			for range 2 {
				if err := s.Accounts().expireApp(context.Background(), scope); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "due" {
				if tx.locks != 2 || tx.reads != 2 {
					t.Fatalf("two attempts: owner locks=%d, user reads=%d", tx.locks, tx.reads)
				}
				if tx.current.Status != "active" || tx.current.Epoch != 5 || tx.current.BanUntil != 0 || tx.current.Appeal != "" || tx.revoked != 1 || tx.audited != 1 {
					t.Fatal("expiry not atomic or repeated")
				}
			} else if tx.current.Status != before.Status || tx.current.Epoch != before.Epoch || tx.audited != 0 || tx.revoked != 0 {
				t.Fatal("unapproved unlock")
			}
		})
	}
}
func TestModerationRejectsUnsafeTargets(t *testing.T) {
	s := Service{}
	tx := &expiryTx{current: domain.User{ID: "user", Epoch: 1, Status: "active"}}
	cmd := UserCommand{Targets: []UserTarget{{ID: "user", Epoch: 1}}, Action: "flag", Reason: "test"}
	if !errors.Is(s.Accounts().applyUsersLocked(tx, domain.Operator{Role: "auditor"}, "app", cmd), domain.ErrForbidden) {
		t.Fatal("auditor write")
	}
	if !errors.Is(s.Accounts().applyUsersLocked(tx, domain.Operator{ID: "user", Role: "admin"}, "app", cmd), domain.ErrConflict) {
		t.Fatal("self moderation")
	}
	cmd.Until = 1
	if !errors.Is(s.Accounts().applyUsersLocked(tx, domain.Operator{Role: "owner"}, "app", cmd), domain.ErrInvalid) {
		t.Fatal("unexpected expiry")
	}
}

func TestModerationDoesNotReorderTheRequest(t *testing.T) {
	s := Service{}
	tx := &expiryTx{current: domain.User{ID: "a", Epoch: 1, Status: "active"}}
	cmd := UserCommand{Targets: []UserTarget{{ID: "b", Epoch: 1}, {ID: "a", Epoch: 1}}, Action: "flag", Reason: "test"}
	err := s.Accounts().applyUsersLocked(tx, domain.Operator{Role: "owner", ID: "a"}, "app", cmd)
	if !errors.Is(err, domain.ErrConflict) || cmd.Targets[0].ID != "b" || tx.locks != 0 || tx.reads != 1 {
		t.Fatal("request reordered or owner lock reacquired")
	}
}
