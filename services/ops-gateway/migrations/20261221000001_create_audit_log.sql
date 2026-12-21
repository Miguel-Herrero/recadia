-- The audit log of the ops gateway: one row for every call, answered or refused. Times are UTC.
-- The gateway's account may insert and nothing else, so what is written cannot be changed by it.
CREATE TABLE `audit_log` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `at` datetime(6) NOT NULL,
  `caller` varchar(128) NOT NULL COMMENT 'who asked, as claimed: "agent:builder"; a refused call keeps whatever was sent, cut',
  `purpose` varchar(128) NOT NULL COMMENT 'the issue or alert the call acts for; a refused call keeps whatever was sent, cut',
  `operation` varchar(128) NOT NULL,
  `arguments` varchar(1024) NOT NULL COMMENT 'the arguments as sent, as JSON, cut: order ids, states and durations; no personal data by construction, but a refused call keeps what it was given',
  `outcome` varchar(24) NOT NULL COMMENT 'ok, cut, refused, unknown_operation, invalid_arguments, not_found or error',
  `rows_returned` int unsigned NOT NULL,
  `detail` varchar(255) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  KEY `idx_audit_log_at` (`at`),
  KEY `idx_audit_log_purpose` (`purpose`, `at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
