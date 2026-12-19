-- Example entity, its outbox, and the read model kept by an idempotent consumer.
CREATE TABLE `items` (
  `id` char(36) NOT NULL,
  `name` varchar(100) NOT NULL,
  `category` varchar(50) NOT NULL,
  `created_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `outbox` (
  `id` char(36) NOT NULL,
  `event_type` varchar(100) NOT NULL,
  `aggregate_id` varchar(64) NOT NULL,
  `payload` json NOT NULL,
  `occurred_at` datetime(6) NOT NULL,
  `published_at` datetime(6) NULL,
  PRIMARY KEY (`id`),
  KEY `idx_outbox_pending` (`published_at`, `occurred_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `processed_events` (
  `consumer` varchar(100) NOT NULL,
  `event_id` char(36) NOT NULL,
  `processed_at` datetime(6) NOT NULL,
  PRIMARY KEY (`consumer`, `event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `category_counts` (
  `category` varchar(50) NOT NULL,
  `items` bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (`category`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
