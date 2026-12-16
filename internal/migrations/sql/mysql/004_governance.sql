-- Search terms are keyed digests. Work items contain only bounded, encrypted payloads.

CREATE TABLE `audit_search` (
  `action_key` varchar(36) NOT NULL,
  `actor_key` varchar(36) NOT NULL,
  `app_id` varchar(36) NOT NULL,
  `created_at` bigint NOT NULL,
  `event_id` varchar(36) NOT NULL,
  `subject_key` varchar(36) NOT NULL,
  PRIMARY KEY (`app_id`,`event_id`),
  INDEX `audit_search_actor_idx` (`app_id`,`actor_key`,`created_at`,`event_id`),
  INDEX `audit_search_subject_idx` (`app_id`,`subject_key`,`created_at`,`event_id`),
  INDEX `audit_search_action_idx` (`app_id`,`action_key`,`created_at`,`event_id`),
  CONSTRAINT `audit_search_event_fk` FOREIGN KEY (`app_id`,`event_id`) REFERENCES `audit_events` (`app_id`,`id`) ON DELETE CASCADE ON UPDATE NO ACTION
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE InnoDB;

CREATE TABLE `operation_work` (
  `app_id` varchar(36) NOT NULL,
  `expires_at` bigint NOT NULL,
  `id` varchar(36) NOT NULL,
  `kind` varchar(24) NOT NULL,
  `payload` longblob NOT NULL,
  `revision` bigint NOT NULL,
  `state` varchar(16) NOT NULL,
  PRIMARY KEY (`app_id`,`id`),
  INDEX `work_pending_idx` (`state`,`app_id`,`id`),
  INDEX `work_expiry_idx` (`app_id`,`expires_at`,`id`)
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE InnoDB;

CREATE TABLE `operation_rules` (
  `app_id` varchar(36) NOT NULL,
  `expires_at` bigint NOT NULL,
  `principal` varchar(36) NOT NULL,
  `profile` varchar(24) NOT NULL,
  `revision` bigint NOT NULL,
  PRIMARY KEY (`app_id`,`principal`)
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE InnoDB;
