package domain

// ManagerRole is scoped to platform and App administration. Organization
// membership and delegated agent permissions have separate policies.
type ManagerRole string

const (
	ManagerOwner   ManagerRole = "owner"
	ManagerAdmin   ManagerRole = "admin"
	ManagerAuditor ManagerRole = "auditor"
)

func (r ManagerRole) Valid() bool {
	return r == ManagerOwner || r == ManagerAdmin || r == ManagerAuditor
}

func (r ManagerRole) CanWrite() bool { return r == ManagerOwner || r == ManagerAdmin }
