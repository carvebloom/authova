-- Transactional, App-local read models. No password, address, raw agent or audit reason.

CREATE TABLE `ops_accounts` (
  `app_id` varchar(36) NOT NULL,
  `appeal` tinyint NOT NULL,
  `ban_until` bigint NOT NULL,
  `created_at` bigint NOT NULL,
  `last_login` bigint NOT NULL,
  `mfa` tinyint NOT NULL,
  `risk` tinyint NOT NULL,
  `status` varchar(16) NOT NULL,
  `user_id` varchar(36) NOT NULL,
  PRIMARY KEY (`app_id`,`user_id`),
  INDEX `ops_accounts_created_idx` (`app_id`,`created_at`,`user_id`),
  INDEX `ops_accounts_status_idx` (`app_id`,`status`,`created_at`,`user_id`),
  INDEX `ops_accounts_risk_idx` (`app_id`,`risk`,`created_at`,`user_id`),
  INDEX `ops_accounts_mfa_idx` (`app_id`,`mfa`,`created_at`,`user_id`),
  INDEX `ops_accounts_appeal_idx` (`app_id`,`appeal`,`created_at`,`user_id`),
  INDEX `ops_accounts_expiry_idx` (`app_id`,`status`,`ban_until`,`user_id`),
  CONSTRAINT `ops_accounts_user_fk` FOREIGN KEY (`app_id`,`user_id`) REFERENCES `users` (`app_id`,`id`) ON DELETE CASCADE ON UPDATE NO ACTION
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE InnoDB;

CREATE TABLE `ops_events` (
  `app_id` varchar(36) NOT NULL,
  `created_at` bigint NOT NULL,
  `event_id` varchar(36) NOT NULL,
  `kind` tinyint NOT NULL,
  `user_id` varchar(36) NOT NULL,
  PRIMARY KEY (`app_id`,`user_id`,`created_at`,`event_id`),
  INDEX `ops_event_kind_idx` (`app_id`,`user_id`,`kind`,`created_at`,`event_id`),
  INDEX `ops_event_fk_idx` (`app_id`,`event_id`),
  CONSTRAINT `ops_event_fk` FOREIGN KEY (`app_id`,`event_id`) REFERENCES `audit_events` (`app_id`,`id`) ON DELETE CASCADE ON UPDATE NO ACTION
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE InnoDB;

CREATE TABLE `ops_counts` (
  `amount` bigint NOT NULL,
  `app_id` varchar(36) NOT NULL,
  `bucket` bigint NOT NULL,
  `metric` varchar(16) NOT NULL,
  `shard` int NOT NULL,
  PRIMARY KEY (`app_id`,`bucket`,`shard`,`metric`)
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE InnoDB;

CREATE TABLE `ops_activity` (
  `app_id` varchar(36) NOT NULL,
  `bucket` bigint NOT NULL,
  `failures` bigint NOT NULL,
  `logins` bigint NOT NULL,
  `user_id` varchar(36) NOT NULL,
  PRIMARY KEY (`app_id`,`bucket`,`user_id`)
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE InnoDB;

CREATE INDEX `sessions_live_idx` ON `sessions` (`app_id`,`status`,`expires_at`);
