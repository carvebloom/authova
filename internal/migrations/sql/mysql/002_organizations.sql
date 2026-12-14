-- Additive organization directory. Existing Apps and persisted credentials are unchanged.
CREATE TABLE `organizations` (
 `id` varchar(36) NOT NULL,
 `app_id` varchar(36) NOT NULL,
 `slug` varchar(63) NOT NULL,
 `name` varchar(200) NOT NULL,
 `status` varchar(24) NOT NULL,
 `config_version` bigint NOT NULL,
 PRIMARY KEY (`id`),
 UNIQUE INDEX `organizations_app_id_key` (`app_id`),
 UNIQUE INDEX `organizations_slug_key` (`slug`),
 UNIQUE INDEX `organizations_app_id_id_key` (`app_id`, `id`),
 CONSTRAINT `organizations_app_id_fkey` FOREIGN KEY (`app_id`) REFERENCES `apps` (`id`) ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT `organizations_status_check` CHECK (status IN ('pending_bootstrap','active','disabled')),
 CONSTRAINT `organizations_version_check` CHECK (config_version > 0),
 CONSTRAINT `organizations_identity_check` CHECK (id <> app_id)
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE=InnoDB;
CREATE TABLE `organization_members` (
 `app_id` varchar(36) NOT NULL,
 `id` varchar(36) NOT NULL,
 `organization_id` varchar(36) NOT NULL,
 `user_id` varchar(36) NOT NULL,
 `role` varchar(16) NOT NULL,
 `status` varchar(16) NOT NULL,
 `config_version` bigint NOT NULL,
 PRIMARY KEY (`app_id`, `id`),
 UNIQUE INDEX `org_members_user_key` (`app_id`, `user_id`),
 UNIQUE INDEX `org_members_org_id_key` (`app_id`, `organization_id`, `id`),
 CONSTRAINT `org_members_org_fkey` FOREIGN KEY (`app_id`, `organization_id`) REFERENCES `organizations` (`app_id`, `id`) ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT `org_members_user_fkey` FOREIGN KEY (`app_id`, `user_id`) REFERENCES `users` (`app_id`, `id`) ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT `org_members_role_check` CHECK (role IN ('owner','admin','member')),
 CONSTRAINT `org_members_status_check` CHECK (status IN ('active','disabled')),
 CONSTRAINT `org_members_version_check` CHECK (config_version > 0)
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE=InnoDB;
CREATE TABLE `organization_client_admissions` (
 `app_id` varchar(36) NOT NULL,
 `id` varchar(36) NOT NULL,
 `organization_id` varchar(36) NOT NULL,
 `member_id` varchar(36) NOT NULL,
 `client_id` varchar(64) NOT NULL,
 `status` varchar(16) NOT NULL,
 `config_version` bigint NOT NULL,
 PRIMARY KEY (`app_id`, `id`),
 UNIQUE INDEX `org_admissions_member_client_key` (`app_id`, `member_id`, `client_id`),
 INDEX `org_admissions_org_member` (`app_id`, `organization_id`, `member_id`),
 CONSTRAINT `org_admissions_member_fkey` FOREIGN KEY (`app_id`, `organization_id`, `member_id`) REFERENCES `organization_members` (`app_id`, `organization_id`, `id`) ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT `org_admissions_client_fkey` FOREIGN KEY (`app_id`, `client_id`) REFERENCES `clients` (`app_id`, `client_id`) ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT `org_admissions_status_check` CHECK (status IN ('active','revoked')),
 CONSTRAINT `org_admissions_version_check` CHECK (config_version > 0)
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE=InnoDB;
CREATE TABLE `organization_tokens` (
 `app_id` varchar(36) NOT NULL,
 `token_id` varchar(36) NOT NULL,
 `organization_id` varchar(36) NOT NULL,
 `member_id` varchar(36) NOT NULL,
 `admission_id` varchar(36) NOT NULL,
 `organization_version` bigint NOT NULL,
 `member_version` bigint NOT NULL,
 `admission_version` bigint NOT NULL,
 PRIMARY KEY (`app_id`, `token_id`),
 INDEX `org_tokens_org_member` (`app_id`, `organization_id`, `member_id`),
 INDEX `org_tokens_admission` (`app_id`, `admission_id`),
 CONSTRAINT `org_tokens_token_fkey` FOREIGN KEY (`app_id`, `token_id`) REFERENCES `access_tokens` (`app_id`, `id`) ON UPDATE NO ACTION ON DELETE CASCADE,
 CONSTRAINT `org_tokens_member_fkey` FOREIGN KEY (`app_id`, `organization_id`, `member_id`) REFERENCES `organization_members` (`app_id`, `organization_id`, `id`) ON UPDATE NO ACTION ON DELETE NO ACTION,
 CONSTRAINT `org_tokens_admission_fkey` FOREIGN KEY (`app_id`, `admission_id`) REFERENCES `organization_client_admissions` (`app_id`, `id`) ON UPDATE NO ACTION ON DELETE NO ACTION
) CHARSET utf8mb4 COLLATE utf8mb4_bin ENGINE=InnoDB;
