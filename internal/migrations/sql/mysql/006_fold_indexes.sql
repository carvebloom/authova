-- Writers must be stopped. The migrator checks projection coverage before DDL.
ALTER TABLE users
  ADD COLUMN mfa tinyint NOT NULL DEFAULT 0,
  ADD COLUMN risk tinyint NOT NULL DEFAULT 0,
  ADD COLUMN appeal tinyint NOT NULL DEFAULT 0,
  ADD COLUMN ban_until bigint NOT NULL DEFAULT 0,
  ADD COLUMN last_login bigint NOT NULL DEFAULT 0;

UPDATE users u JOIN ops_accounts p ON p.app_id=u.app_id AND p.user_id=u.id
SET u.mfa=p.mfa,u.risk=p.risk,u.appeal=p.appeal,u.ban_until=p.ban_until,u.last_login=p.last_login;

ALTER TABLE users
  ADD INDEX users_created_idx (app_id,created_at,id),
  ADD INDEX users_status_idx (app_id,status,created_at,id),
  ADD INDEX users_risk_idx (app_id,risk,created_at,id),
  ADD INDEX users_mfa_idx (app_id,mfa,created_at,id),
  ADD INDEX users_appeal_idx (app_id,appeal,created_at,id),
  ADD INDEX users_expiry_idx (app_id,status,ban_until,id);

-- Platform events (empty app_id) have no App search keys.
ALTER TABLE audit_events
  ADD COLUMN action_key varchar(36) NOT NULL DEFAULT '',
  ADD COLUMN actor_key varchar(36) NOT NULL DEFAULT '',
  ADD COLUMN subject_key varchar(36) NOT NULL DEFAULT '';

UPDATE audit_events a JOIN audit_search s ON s.app_id=a.app_id AND s.event_id=a.id
SET a.action_key=s.action_key,a.actor_key=s.actor_key,a.subject_key=s.subject_key;

ALTER TABLE audit_events
  ADD INDEX audit_events_actor_idx (app_id,actor_key,created_at,id),
  ADD INDEX audit_events_subject_idx (app_id,subject_key,created_at,id),
  ADD INDEX audit_events_action_idx (app_id,action_key,created_at,id);

DROP TABLE audit_search, ops_accounts, owner_locks;
