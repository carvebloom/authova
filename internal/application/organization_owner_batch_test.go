package application

import (
	"errors"
	"slices"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type ownerBatchLegacyTx struct {
	ports.AppTx
	users                          map[string]domain.User
	memberships                    map[string][]string
	roles                          map[string]string
	reads                          []string
	membershipReads, writes, locks int
}

func (t *ownerBatchLegacyTx) User(id string, lock bool) (domain.User, error) {
	if !lock {
		return domain.User{}, domain.ErrForbidden
	}
	t.reads = append(t.reads, id)
	u, ok := t.users[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}
func (t *ownerBatchLegacyTx) PutUser(u domain.User) error {
	t.users[u.ID] = u
	t.writes++
	return nil
}
func (t *ownerBatchLegacyTx) AdminRole(id string) (string, error) {
	if role := t.roles[id]; role != "" {
		return role, nil
	}
	return "", domain.ErrNotFound
}
func (t *ownerBatchLegacyTx) RevokeSessions(string) error { return nil }
func (t *ownerBatchLegacyTx) Audit(domain.Audit) error    { return nil }
func (t *ownerBatchLegacyTx) LockOwners() error           { t.locks++; return nil }
func (t *ownerBatchLegacyTx) CountOwners() (int, error)   { return 2, nil }
func (t *ownerBatchLegacyTx) UserMemberships(id string) ([]domain.OrganizationMember, error) {
	t.membershipReads++
	var members []domain.OrganizationMember
	for _, org := range t.memberships[id] {
		members = append(members, domain.OrganizationMember{OrganizationID: org, Role: "owner", Status: "active"})
	}
	return members, nil
}
func (t *ownerBatchLegacyTx) ViewOrganization(id string) ports.OrganizationView {
	return ownerBatchView{tx: t, id: id}
}

type ownerBatchView struct {
	ports.OrganizationView
	tx *ownerBatchLegacyTx
	id string
}

func (v ownerBatchView) Organization() (domain.Organization, error) {
	return domain.Organization{ID: v.id, Status: "active"}, nil
}
func (v ownerBatchView) OrganizationOwnerCount() (int, error) {
	count := 0
	for user, orgs := range v.tx.memberships {
		if slices.Contains(orgs, v.id) && v.tx.users[user].Status == "active" {
			count++
		}
	}
	return count, nil
}

type ownerBatchTx struct {
	*ownerBatchLegacyTx
	loads         int
	requested     []string
	stateErr      error
	missingCounts bool
}

func (t *ownerBatchTx) OrganizationOwnerState(users []string) (map[string][]string, map[string]int, error) {
	t.loads++
	t.requested = slices.Clone(users)
	memberships := make(map[string][]string)
	counts := make(map[string]int)
	for _, user := range users {
		memberships[user] = slices.Clone(t.memberships[user])
		for _, org := range memberships[user] {
			counts[org], _ = (ownerBatchView{tx: t.ownerBatchLegacyTx, id: org}).OrganizationOwnerCount()
		}
	}
	if t.missingCounts {
		clear(counts)
	}
	return memberships, counts, t.stateErr
}

func newOwnerBatchTx(reserve bool) *ownerBatchTx {
	tx := &ownerBatchTx{ownerBatchLegacyTx: &ownerBatchLegacyTx{
		users: make(map[string]domain.User), memberships: make(map[string][]string), roles: make(map[string]string),
	}}
	for _, id := range []string{"a", "b"} {
		tx.users[id] = domain.User{ID: id, Status: "active", Epoch: 1, PasswordHash: "existing"}
		tx.memberships[id] = []string{"org"}
	}
	if reserve {
		tx.users["reserve"] = domain.User{ID: "reserve", Status: "active", Epoch: 1}
		tx.memberships["reserve"] = []string{"org"}
	}
	return tx
}

func TestBatchOwnerProtectionPreservesSequentialPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		reserve      bool
		want         error
		writes       int
	}{
		{"last-owner-disable", "disable", false, domain.ErrConflict, 1},
		{"remaining-owner-disable", "disable", true, nil, 2},
		{"reset-does-not-decrement-active-count", "reset_password", false, nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := newOwnerBatchTx(tc.reserve)
			cmd := UserCommand{Action: tc.action, Reason: "batch owner policy", Targets: []UserTarget{{ID: "b", Epoch: 1}, {ID: "a", Epoch: 1}}}
			err := new(Service).Accounts().applyUsersLocked(tx, domain.Operator{ID: "actor", Role: "owner"}, "app", cmd)
			if !errors.Is(err, tc.want) || tx.writes != tc.writes {
				t.Fatalf("decision=%v writes=%d", err, tx.writes)
			}
			if tx.loads != 1 || tx.membershipReads != 0 || tx.locks != 0 || !slices.Equal(tx.requested, []string{"a", "b"}) || !slices.Equal(tx.reads, []string{"a", "b"}) || cmd.Targets[0].ID != "b" {
				t.Fatal("batch lookup, user locks, or request ordering changed")
			}
			if tc.want == nil {
				for _, id := range []string{"a", "b"} {
					u := tx.users[id]
					if tc.action == "disable" && u.Status != "disabled" || tc.action == "reset_password" && (u.Status != "active" || !u.ResetRequired) {
						t.Fatal("account transition changed")
					}
				}
			}
		})
	}
}

func TestBatchOwnerProtectionKeepsRejectionOrder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ownerBatchTx, *UserCommand)
		want   error
		loads  int
		writes int
	}{
		{"stale-first", func(x *ownerBatchTx, c *UserCommand) { c.Targets[0].Epoch++ }, domain.ErrConflict, 0, 0},
		{"ineligible-first", func(x *ownerBatchTx, c *UserCommand) {
			c.Action = "reset_password"
			u := x.users["a"]
			u.PasswordHash = ""
			x.users["a"] = u
		}, domain.ErrConflict, 0, 0},
		{"snapshot-failure", func(x *ownerBatchTx, c *UserCommand) { x.stateErr = domain.ErrUnavailable }, domain.ErrUnavailable, 1, 0},
		{"incomplete-snapshot", func(x *ownerBatchTx, c *UserCommand) { x.missingCounts = true }, domain.ErrUnavailable, 1, 0},
		{"stale-later", func(x *ownerBatchTx, c *UserCommand) { c.Targets[1].Epoch++ }, domain.ErrConflict, 1, 1},
		{"app-owner-reset", func(x *ownerBatchTx, c *UserCommand) { c.Action = "reset_password"; x.roles["b"] = "owner" }, domain.ErrForbidden, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := newOwnerBatchTx(true)
			cmd := UserCommand{Action: "disable", Reason: "batch owner policy", Targets: []UserTarget{{ID: "a", Epoch: 1}, {ID: "b", Epoch: 1}}}
			tc.change(tx, &cmd)
			err := new(Service).Accounts().applyUsersLocked(tx, domain.Operator{ID: "actor", Role: "owner"}, "app", cmd)
			if !errors.Is(err, tc.want) || tx.loads != tc.loads || tx.writes != tc.writes || tx.membershipReads != 0 {
				t.Fatalf("decision=%v loads=%d writes=%d fallback=%d", err, tx.loads, tx.writes, tx.membershipReads)
			}
		})
	}
}

func TestBatchOwnerProtectionLegacyFallback(t *testing.T) {
	tx := newOwnerBatchTx(false).ownerBatchLegacyTx
	cmd := UserCommand{Action: "disable", Reason: "batch owner policy", Targets: []UserTarget{{ID: "a", Epoch: 1}, {ID: "b", Epoch: 1}}}
	err := new(Service).Accounts().applyUsersLocked(tx, domain.Operator{ID: "actor", Role: "owner"}, "app", cmd)
	if !errors.Is(err, domain.ErrConflict) || tx.writes != 1 || tx.membershipReads != 2 || tx.locks != 0 {
		t.Fatal("legacy transaction lost sequential last-owner protection", err)
	}
}
