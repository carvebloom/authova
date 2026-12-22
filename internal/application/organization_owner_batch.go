package application

import "github.com/carvebloom/authova/internal/domain"

// Optional transaction-local capability. Implementations read owner memberships
// and effective counts under the caller's existing exclusive directory locks.
// Each user's slice contains only active owner memberships of active directories;
// counts include active accounts only, matching OrganizationOwnerCount.
// Keeping this outside ports leaves existing transaction implementations valid.
type organizationOwnerStateReader interface {
	OrganizationOwnerState([]string) (map[string][]string, map[string]int, error)
}

type organizationOwnerBatch struct {
	lockedUserChange
	reader      organizationOwnerStateReader
	users       []string
	disable     bool
	loaded      bool
	memberships map[string][]string
	counts      map[string]int
	err         error
}

func withOrganizationOwnerState(t lockedUserChange, c UserCommand) lockedUserChange {
	if c.Action != "disable" && c.Action != "reset_password" {
		return t
	}
	reader, ok := t.(organizationOwnerStateReader)
	if !ok {
		return t
	}
	users := make([]string, len(c.Targets))
	for i, target := range c.Targets {
		users[i] = target.ID
	}
	return &organizationOwnerBatch{lockedUserChange: t, reader: reader, users: users, disable: c.Action == "disable"}
}

func (t *organizationOwnerBatch) protectOrganizationOwner(user string) error {
	// Load only when the original guard would execute: stale targets and
	// action-specific eligibility errors retain their original rejection order.
	if !t.loaded {
		t.loaded = true
		var counts map[string]int
		t.memberships, counts, t.err = t.reader.OrganizationOwnerState(t.users)
		t.counts = make(map[string]int, len(counts))
		for org, count := range counts {
			t.counts[org] = count
		}
	}
	if t.err != nil {
		return t.err
	}
	for _, org := range t.memberships[user] {
		count, ok := t.counts[org]
		if !ok || count < 0 {
			return domain.ErrUnavailable
		}
		if count <= 1 {
			return domain.ErrConflict
		}
	}
	if t.disable {
		// The caller applies this target immediately. Any failure aborts the
		// whole command/transaction, so this state must never escape the command.
		for _, org := range t.memberships[user] {
			t.counts[org]--
		}
	}
	// ResetRequired does not alter OrganizationOwnerCount's active-account
	// predicate. Password resets must retain that existing policy.
	return nil
}
