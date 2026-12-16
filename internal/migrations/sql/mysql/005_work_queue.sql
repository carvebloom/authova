ALTER TABLE `operation_work`
  ADD COLUMN `maker_key` varchar(36) NOT NULL,
  ADD COLUMN `served_at` bigint NOT NULL,
  ADD INDEX `work_maker_idx` (`app_id`,`maker_key`,`id`),
  ADD INDEX `work_review_idx` (`app_id`,`maker_key`,`kind`,`id`),
  ADD INDEX `work_turn_idx` (`app_id`,`state`,`served_at`,`id`);
