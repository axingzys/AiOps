-- AI Copilot M3: Incident RCA feedback fields.

ALTER TABLE `ai_incidents`
  ADD COLUMN `confirmed_root_cause_id` bigint unsigned DEFAULT 0 AFTER `unknowns_json`,
  ADD COLUMN `feedback_status` varchar(32) DEFAULT NULL AFTER `confirmed_root_cause_id`,
  ADD COLUMN `feedback_note` text AFTER `feedback_status`,
  ADD KEY `idx_ai_incidents_feedback_status` (`feedback_status`);
