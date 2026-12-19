-- MySQL 8.4. Keep writers stopped. Foreign keys are replaced atomically per table.
-- Preserve the original units of microsecond scheduling fields.

ALTER TABLE access_tokens
  ADD CONSTRAINT ck_access_tokens_binding CHECK ((user_id IS NULL AND session_id IS NULL AND family_id IS NULL) OR (user_id IS NOT NULL AND session_id IS NOT NULL)),
  MODIFY COLUMN revoked tinyint NOT NULL,
  ADD CONSTRAINT ck_access_tokens_revoked CHECK (revoked IN (0,1)),
  RENAME INDEX app_id TO idx_access_tokens_app_id_client_id,
  RENAME INDEX app_id_2 TO idx_access_tokens_app_id_user_id,
  RENAME INDEX app_id_3 TO idx_access_tokens_app_id_session_id,
  RENAME INDEX app_id_4 TO idx_access_tokens_app_id_family_id,
  DROP FOREIGN KEY access_tokens_ibfk_1,
  ADD CONSTRAINT fk_access_tokens_clients FOREIGN KEY (app_id,client_id) REFERENCES clients (app_id,client_id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY access_tokens_ibfk_2,
  ADD CONSTRAINT fk_access_tokens_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY access_tokens_ibfk_3,
  ADD CONSTRAINT fk_access_tokens_sessions FOREIGN KEY (app_id,session_id) REFERENCES sessions (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY access_tokens_ibfk_4,
  ADD CONSTRAINT fk_access_tokens_refresh_families FOREIGN KEY (app_id,family_id) REFERENCES refresh_families (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE admin_grants
  DROP FOREIGN KEY admin_grants_ibfk_1,
  ADD CONSTRAINT fk_admin_grants_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE agent_grants
  ADD CONSTRAINT ck_agent_grants_version CHECK (config_version > 0),
  ADD CONSTRAINT ck_agent_grants_status CHECK (status IN ('active','revoked')),
  DROP FOREIGN KEY agent_grants_ibfk_1,
  ADD CONSTRAINT fk_agent_grants_agents FOREIGN KEY (app_id,agent_id) REFERENCES agents (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY agent_grants_ibfk_2,
  ADD CONSTRAINT fk_agent_grants_agent_installations FOREIGN KEY (app_id,installation_id) REFERENCES agent_installations (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY agent_grants_ibfk_3,
  ADD CONSTRAINT fk_agent_grants_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE agent_installations
  ADD CONSTRAINT ck_agent_installations_version CHECK (config_version > 0),
  ADD CONSTRAINT ck_agent_installations_status CHECK (status IN ('active','disabled')),
  ADD INDEX idx_agent_installations_expiry (app_id,expires_at),
  DROP FOREIGN KEY agent_installations_ibfk_1,
  ADD CONSTRAINT fk_agent_installations_agents FOREIGN KEY (app_id,agent_id) REFERENCES agents (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY agent_installations_ibfk_2,
  ADD CONSTRAINT fk_agent_installations_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE agent_tokens
  ADD CONSTRAINT ck_agent_tokens_mode CHECK ((mode = 'delegated' AND user_id <> '') OR (mode = 'autonomous' AND user_id = '')),
  ADD CONSTRAINT ck_agent_tokens_versions CHECK (agent_version > 0 AND installation_version > 0 AND grant_version > 0),
  RENAME INDEX app_id TO idx_agent_tokens_app_id_agent_id,
  RENAME INDEX app_id_2 TO idx_agent_tokens_app_id_installation_id,
  DROP FOREIGN KEY agent_tokens_ibfk_1,
  ADD CONSTRAINT fk_agent_tokens_access_tokens FOREIGN KEY (app_id,token_id) REFERENCES access_tokens (app_id,id) ON DELETE CASCADE ON UPDATE NO ACTION,
  DROP FOREIGN KEY agent_tokens_ibfk_2,
  ADD CONSTRAINT fk_agent_tokens_agents FOREIGN KEY (app_id,agent_id) REFERENCES agents (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY agent_tokens_ibfk_3,
  ADD CONSTRAINT fk_agent_tokens_agent_installations FOREIGN KEY (app_id,installation_id) REFERENCES agent_installations (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY agent_tokens_ibfk_4,
  ADD CONSTRAINT fk_agent_tokens_agent_grants FOREIGN KEY (app_id,grant_id) REFERENCES agent_grants (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE agents
  ADD CONSTRAINT ck_agents_version CHECK (config_version > 0),
  ADD CONSTRAINT ck_agents_status CHECK (status IN ('active','disabled')),
  RENAME INDEX app_id TO uk_agents_app_id_client_id,
  DROP FOREIGN KEY agents_ibfk_1,
  ADD CONSTRAINT fk_agents_clients FOREIGN KEY (app_id,client_id) REFERENCES clients (app_id,client_id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE apps
  ADD CONSTRAINT ck_apps_version CHECK (config_version > 0),
  MODIFY COLUMN require_mfa tinyint NOT NULL DEFAULT 0,
  ADD CONSTRAINT ck_apps_require_mfa CHECK (require_mfa IN (0,1)),
  RENAME INDEX app_key TO uk_apps_app_key,
  RENAME INDEX slug TO uk_apps_slug;

ALTER TABLE challenges
  RENAME INDEX app_id TO idx_challenges_app_id_flow_id,
  DROP FOREIGN KEY challenges_ibfk_1,
  ADD CONSTRAINT fk_challenges_flows FOREIGN KEY (app_id,flow_id) REFERENCES flows (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE clients
  ADD CONSTRAINT ck_clients_status CHECK (status IN ('active','disabled')),
  ADD CONSTRAINT ck_clients_introspection_count CHECK (introspection_count >= 0),
  ADD CONSTRAINT ck_clients_kind CHECK (kind IN ('public','confidential')),
  RENAME INDEX app_id TO uk_clients_app_id_client_id,
  DROP FOREIGN KEY clients_ibfk_1,
  ADD CONSTRAINT fk_clients_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE codes
  MODIFY COLUMN used tinyint NOT NULL,
  ADD CONSTRAINT ck_codes_used CHECK (used IN (0,1)),
  ADD INDEX idx_codes_expiry (app_id,expires_at),
  RENAME INDEX app_id TO idx_codes_app_id_flow_id,
  DROP FOREIGN KEY codes_ibfk_1,
  ADD CONSTRAINT fk_codes_flows FOREIGN KEY (app_id,flow_id) REFERENCES flows (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE connections
  DROP FOREIGN KEY connections_ibfk_1,
  ADD CONSTRAINT fk_connections_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE external_identities
  DROP FOREIGN KEY external_identities_ibfk_1,
  ADD CONSTRAINT fk_external_identities_connections FOREIGN KEY (app_id,connection_id) REFERENCES connections (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY external_identities_ibfk_2,
  ADD CONSTRAINT fk_external_identities_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE flows
  RENAME INDEX app_id TO idx_flows_app_id_client_id,
  DROP FOREIGN KEY flows_ibfk_1,
  ADD CONSTRAINT fk_flows_clients FOREIGN KEY (app_id,client_id) REFERENCES clients (app_id,client_id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE idempotency
  ADD INDEX idx_idempotency_expiry (app_id,expires_at),
  DROP FOREIGN KEY idempotency_ibfk_1,
  ADD CONSTRAINT fk_idempotency_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE identifiers
  RENAME INDEX app_id TO idx_identifiers_app_id_user_id,
  DROP FOREIGN KEY identifiers_ibfk_1,
  ADD CONSTRAINT fk_identifiers_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE management_sessions
  MODIFY COLUMN revoked tinyint NOT NULL,
  ADD CONSTRAINT ck_management_sessions_revoked CHECK (revoked IN (0,1)),
  ADD INDEX idx_management_sessions_expiry (expires_at),
  RENAME INDEX operator_id TO idx_management_sessions_operator,
  DROP FOREIGN KEY management_sessions_ibfk_1,
  ADD CONSTRAINT fk_management_sessions_operators FOREIGN KEY (operator_id) REFERENCES operators (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE oauth_consents
  RENAME INDEX app_id TO idx_oauth_consents_app_id_client_id,
  DROP FOREIGN KEY oauth_consents_ibfk_1,
  ADD CONSTRAINT fk_oauth_consents_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY oauth_consents_ibfk_2,
  ADD CONSTRAINT fk_oauth_consents_clients FOREIGN KEY (app_id,client_id) REFERENCES clients (app_id,client_id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE operation_work
  RENAME COLUMN served_at TO served_at_us;

ALTER TABLE operators
  ADD CONSTRAINT ck_operators_status CHECK (status IN ('active','disabled','quarantined')),
  RENAME INDEX email_digest TO uk_operators_email_digest;

ALTER TABLE ops_activity
  ADD CONSTRAINT ck_ops_activity_failures CHECK (failures >= 0),
  ADD CONSTRAINT ck_ops_activity_logins CHECK (logins >= 0);

ALTER TABLE organization_tokens
  ADD CONSTRAINT ck_organization_tokens_versions CHECK (organization_version > 0 AND member_version > 0 AND admission_version > 0);

ALTER TABLE outbox
  MODIFY COLUMN outcome_unknown tinyint NOT NULL DEFAULT 0,
  ADD CONSTRAINT ck_outbox_outcome_unknown CHECK (outcome_unknown IN (0,1)),
  ADD CONSTRAINT ck_outbox_attempts CHECK (attempts >= 0),
  ADD CONSTRAINT ck_outbox_completed CHECK (completed IN (0,1,2)),
  DROP FOREIGN KEY outbox_ibfk_1,
  ADD CONSTRAINT fk_outbox_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE outbox_dispatch
  RENAME COLUMN last_dispatch_at TO last_dispatch_at_us,
  RENAME COLUMN next_dispatch_at TO next_dispatch_at_us,
  DROP FOREIGN KEY outbox_dispatch_ibfk_1,
  ADD CONSTRAINT fk_outbox_dispatch_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE passkey_ceremonies
  DROP INDEX passkey_ceremonies_expiry,
  ADD INDEX idx_passkey_ceremonies_expiry (app_id,expires_at),
  DROP FOREIGN KEY passkey_ceremonies_ibfk_1,
  ADD CONSTRAINT fk_passkey_ceremonies_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE passkeys
  ADD CONSTRAINT ck_passkeys_version CHECK (config_version > 0),
  ADD CONSTRAINT ck_passkeys_dates CHECK (updated_at >= created_at),
  RENAME INDEX app_id TO uk_passkeys_app_id_credential_hash,
  DROP FOREIGN KEY passkeys_ibfk_1,
  ADD CONSTRAINT fk_passkeys_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE platform_idempotency
  ADD INDEX idx_platform_idempotency_expiry (expires_at),
  DROP FOREIGN KEY platform_idempotency_ibfk_1,
  ADD CONSTRAINT fk_platform_idempotency_operators FOREIGN KEY (operator_id) REFERENCES operators (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE refresh_families
  MODIFY COLUMN revoked tinyint NOT NULL,
  ADD CONSTRAINT ck_refresh_families_revoked CHECK (revoked IN (0,1)),
  ADD INDEX idx_refresh_families_expiry (app_id,expires_at),
  RENAME INDEX app_id TO idx_refresh_families_app_id_session_id,
  RENAME INDEX app_id_2 TO idx_refresh_families_app_id_client_id,
  DROP FOREIGN KEY refresh_families_ibfk_1,
  ADD CONSTRAINT fk_refresh_families_sessions FOREIGN KEY (app_id,session_id) REFERENCES sessions (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION,
  DROP FOREIGN KEY refresh_families_ibfk_2,
  ADD CONSTRAINT fk_refresh_families_clients FOREIGN KEY (app_id,client_id) REFERENCES clients (app_id,client_id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE refresh_tokens
  MODIFY COLUMN used tinyint NOT NULL,
  ADD CONSTRAINT ck_refresh_tokens_used CHECK (used IN (0,1)),
  ADD CONSTRAINT ck_refresh_tokens_generation CHECK (generation >= 0),
  RENAME INDEX app_id TO uk_refresh_tokens_app_id_family_id_generation,
  DROP FOREIGN KEY refresh_tokens_ibfk_1,
  ADD CONSTRAINT fk_refresh_tokens_refresh_families FOREIGN KEY (app_id,family_id) REFERENCES refresh_families (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE sessions
  ADD CONSTRAINT ck_sessions_status CHECK (status IN ('active','revoked','expired')),
  ADD CONSTRAINT ck_sessions_session_epoch CHECK (session_epoch >= 0),
  RENAME INDEX app_id TO uk_sessions_app_id_handle_digest,
  DROP FOREIGN KEY sessions_ibfk_1,
  ADD CONSTRAINT fk_sessions_users FOREIGN KEY (app_id,user_id) REFERENCES users (app_id,id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE signing_keys
  MODIFY COLUMN current_key tinyint NOT NULL,
  ADD CONSTRAINT ck_signing_keys_current_key CHECK (current_key IN (0,1)),
  DROP FOREIGN KEY signing_keys_ibfk_1,
  ADD CONSTRAINT fk_signing_keys_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;

ALTER TABLE users
  ADD CONSTRAINT ck_users_mfa CHECK (mfa IN (0,1)),
  ADD CONSTRAINT ck_users_risk CHECK (risk IN (0,1)),
  ADD CONSTRAINT ck_users_appeal CHECK (appeal IN (0,1)),
  ADD CONSTRAINT ck_users_status CHECK (status IN ('active','disabled','deleted','quarantined')),
  ADD CONSTRAINT ck_users_session_epoch CHECK (session_epoch >= 0),
  ADD CONSTRAINT ck_users_ban_until CHECK (ban_until >= 0),
  ADD CONSTRAINT ck_users_last_login CHECK (last_login >= 0),
  DROP FOREIGN KEY users_ibfk_1,
  ADD CONSTRAINT fk_users_apps FOREIGN KEY (app_id) REFERENCES apps (id) ON DELETE NO ACTION ON UPDATE NO ACTION;
