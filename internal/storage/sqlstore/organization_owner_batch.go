package sqlstore

import (
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// OrganizationOwnerState is an optional application capability, deliberately not
// part of AppTx. The ordinary App write path has already exclusively locked all
// realm directories; SubmitUsers/ChangeJob also hold the application owner lock.
// Nothing here opens another transaction, changes scope, or substitutes a read
// for those locks. The result lives for one uniform account command only.
func (t *tx) OrganizationOwnerState(users []string) (map[string][]string, map[string]int, error) {
	if !t.write || t.app == "" {
		return nil, nil, domain.ErrForbidden
	}
	if len(users) < 1 || len(users) > 50 {
		return nil, nil, domain.ErrInvalid
	}
	args := make([]any, 0, len(users)+3)
	args = append(args, t.app)
	for _, user := range users {
		args = append(args, user)
	}
	args = append(args, t.app, len(users)*ports.MaxRealmOrganizations+1)
	// Count every effective owner in affected directories, including owners
	// outside the command. User IDs are parameters, never SQL fragments. The
	// joins bind app_id throughout, even when another realm reuses a user ID.
	q := `WITH target_owners AS (
 SELECT m.user_id,m.organization_id
 FROM organization_members m
 JOIN organizations o ON o.app_id=m.app_id AND o.id=m.organization_id
 WHERE m.app_id=? AND m.user_id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(users)), ",") + `)
 AND m.role='owner' AND m.status='active' AND o.status='active'
), owner_counts AS (
 SELECT m.organization_id,COUNT(*) AS owners
 FROM organization_members m
 JOIN users u ON u.app_id=m.app_id AND u.id=m.user_id
 JOIN (SELECT DISTINCT organization_id FROM target_owners) affected ON affected.organization_id=m.organization_id
 WHERE m.app_id=? AND m.role='owner' AND m.status='active' AND u.status='active'
 GROUP BY m.organization_id
)
SELECT target.user_id,target.organization_id,COALESCE(counts.owners,0)
FROM target_owners target
LEFT JOIN owner_counts counts ON counts.organization_id=target.organization_id
ORDER BY target.user_id,target.organization_id LIMIT ?`
	rows, err := t.rows(q, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	memberships := make(map[string][]string)
	counts := make(map[string]int)
	n := 0
	for rows.Next() {
		var user, org string
		var count int
		if err := rows.Scan(&user, &org, &count); err != nil {
			return nil, nil, classify(err)
		}
		n++
		if n > len(users)*ports.MaxRealmOrganizations {
			return nil, nil, domain.ErrUnavailable
		}
		memberships[user] = append(memberships[user], org)
		counts[org] = count
	}
	if err := rows.Err(); err != nil {
		return nil, nil, classify(err)
	}
	return memberships, counts, nil
}
