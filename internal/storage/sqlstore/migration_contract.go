package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
)

// This query intentionally describes v6 source columns. Keep it independent of
// the latest planner model: later releases may rename or retire those columns.
// Check before Atlas bookkeeping and report only the first incompatible table.
const checkV7Source = `SELECT CASE
 WHEN EXISTS (SELECT 1 FROM access_tokens WHERE NOT ((revoked IN (0,1)) AND ((user_id IS NULL AND session_id IS NULL AND family_id IS NULL) OR (user_id IS NOT NULL AND session_id IS NOT NULL)))) THEN 'access_tokens'
 WHEN EXISTS (SELECT 1 FROM agent_grants WHERE NOT ((status IN ('active','revoked')) AND (config_version > 0))) THEN 'agent_grants'
 WHEN EXISTS (SELECT 1 FROM agent_installations WHERE NOT ((status IN ('active','disabled')) AND (config_version > 0))) THEN 'agent_installations'
 WHEN EXISTS (SELECT 1 FROM agent_tokens WHERE NOT ((agent_version > 0 AND installation_version > 0 AND grant_version > 0) AND ((mode = 'delegated' AND user_id <> '') OR (mode = 'autonomous' AND user_id = '')))) THEN 'agent_tokens'
 WHEN EXISTS (SELECT 1 FROM agents WHERE NOT ((status IN ('active','disabled')) AND (config_version > 0))) THEN 'agents'
 WHEN EXISTS (SELECT 1 FROM apps WHERE NOT ((require_mfa IN (0,1)) AND (config_version > 0))) THEN 'apps'
 WHEN EXISTS (SELECT 1 FROM clients WHERE NOT ((status IN ('active','disabled')) AND (introspection_count >= 0) AND (kind IN ('public','confidential')))) THEN 'clients'
 WHEN EXISTS (SELECT 1 FROM codes WHERE NOT ((used IN (0,1)))) THEN 'codes'
 WHEN EXISTS (SELECT 1 FROM management_sessions WHERE NOT ((revoked IN (0,1)))) THEN 'management_sessions'
 WHEN EXISTS (SELECT 1 FROM operators WHERE NOT ((status IN ('active','disabled','quarantined')))) THEN 'operators'
 WHEN EXISTS (SELECT 1 FROM ops_activity WHERE NOT ((failures >= 0) AND (logins >= 0))) THEN 'ops_activity'
 WHEN EXISTS (SELECT 1 FROM organization_tokens WHERE NOT ((organization_version > 0 AND member_version > 0 AND admission_version > 0))) THEN 'organization_tokens'
 WHEN EXISTS (SELECT 1 FROM outbox WHERE NOT ((outcome_unknown IN (0,1)) AND (attempts >= 0) AND (completed IN (0,1,2)))) THEN 'outbox'
 WHEN EXISTS (SELECT 1 FROM passkeys WHERE NOT ((updated_at >= created_at) AND (config_version > 0))) THEN 'passkeys'
 WHEN EXISTS (SELECT 1 FROM refresh_families WHERE NOT ((revoked IN (0,1)))) THEN 'refresh_families'
 WHEN EXISTS (SELECT 1 FROM refresh_tokens WHERE NOT ((used IN (0,1)) AND (generation >= 0))) THEN 'refresh_tokens'
 WHEN EXISTS (SELECT 1 FROM sessions WHERE NOT ((status IN ('active','revoked','expired')) AND (session_epoch >= 0))) THEN 'sessions'
 WHEN EXISTS (SELECT 1 FROM signing_keys WHERE NOT ((current_key IN (0,1)))) THEN 'signing_keys'
 WHEN EXISTS (SELECT 1 FROM users WHERE NOT ((mfa IN (0,1)) AND (risk IN (0,1)) AND (appeal IN (0,1)) AND (status IN ('active','disabled','deleted','quarantined')) AND (session_epoch >= 0) AND (ban_until >= 0) AND (last_login >= 0))) THEN 'users'
 ELSE '' END`

func verifyV7Source(ctx context.Context, c *sql.Conn) error {
	var invalid string
	if err := c.QueryRowContext(ctx, checkV7Source).Scan(&invalid); err != nil {
		return err
	}
	if invalid != "" {
		return fmt.Errorf("v7 source violates constraints on %s", invalid)
	}
	return nil
}
