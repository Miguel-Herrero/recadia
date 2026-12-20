-- Orders, and the outbox that announces every change to them. Times are UTC.
CREATE TABLE `orders` (
  `id` char(36) NOT NULL,
  `idempotency_key` varchar(128) NOT NULL,
  `shop_id` varchar(64) NOT NULL,
  `customer_id` varchar(64) NOT NULL COMMENT 'personal data: pseudonymous customer reference',
  `pickup_lat` double NOT NULL,
  `pickup_lng` double NOT NULL,
  `dropoff_lat` double NOT NULL COMMENT 'personal data: the customer''s location',
  `dropoff_lng` double NOT NULL COMMENT 'personal data: the customer''s location',
  `city` varchar(64) NOT NULL,
  `state` enum('placed','accepted','preparing','picked_up','delivered','cancelled') NOT NULL,
  `cancel_reason` varchar(500) NULL COMMENT 'personal data: free text',
  `cancelled_with_cost` tinyint(1) NOT NULL DEFAULT 0,
  `created_at` datetime(6) NOT NULL,
  `updated_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uq_orders_idempotency_key` (`idempotency_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `outbox` (
  `id` char(36) NOT NULL,
  `event_type` varchar(100) NOT NULL,
  `aggregate_id` varchar(64) NOT NULL,
  `payload` json NOT NULL COMMENT 'personal data: customer reference, drop-off location and cancel reason',
  `occurred_at` datetime(6) NOT NULL,
  `published_at` datetime(6) NULL,
  PRIMARY KEY (`id`),
  KEY `idx_outbox_pending` (`published_at`, `occurred_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
