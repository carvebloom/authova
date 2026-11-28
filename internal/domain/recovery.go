package domain

// Quarantined is a recovery fence, not an ordinary reversible suspension.
// Only the local recovery workflow can release it after credential review.
const Quarantined = "quarantined"

type RecoveryFact string

const (
	RecoverySessions               RecoveryFact = "sessions"
	RecoveryFamilies               RecoveryFact = "refresh_families"
	RecoveryFlows                  RecoveryFact = "flows"
	RecoveryOrganizationMembers    RecoveryFact = "organization_members"
	RecoveryOrganizationAdmissions RecoveryFact = "organization_client_admissions"
)

type RecoveryBatch struct {
	After            string
	Scanned, Changed int
}
