-- Orders being dispatched, the offers made for them, which courier holds what, the outbox,
-- and the events already consumed.
CREATE TABLE `dispatch_orders` (
  `id` varchar(64) NOT NULL,
  `city` varchar(64) NOT NULL,
  `pickup_lat` double NOT NULL,
  `pickup_lng` double NOT NULL,
  `accepted_at` datetime(6) NOT NULL COMMENT 'when the shop accepted, from the orders event',
  `state` varchar(16) NOT NULL COMMENT 'waiting, offered, assigned or closed',
  `courier_id` varchar(64) NULL COMMENT 'personal data: pseudonymous courier reference, set once assigned',
  `next_attempt_at` datetime(6) NOT NULL COMMENT 'a waiting order is offered no sooner than this',
  `first_offer_at` datetime(6) NULL,
  `first_offer_outcome` varchar(8) NULL COMMENT 'within or late, counted once for the first-offer SLO',
  PRIMARY KEY (`id`),
  KEY `idx_dispatch_orders_due` (`state`, `next_attempt_at`),
  KEY `idx_dispatch_orders_age` (`state`, `city`, `accepted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `offers` (
  `id` char(36) NOT NULL,
  `order_id` varchar(64) NOT NULL,
  `courier_id` varchar(64) NOT NULL COMMENT 'personal data: pseudonymous courier reference',
  `status` varchar(16) NOT NULL COMMENT 'open, accepted, rejected, expired or withdrawn',
  `created_at` datetime(6) NOT NULL,
  `expires_at` datetime(6) NOT NULL,
  PRIMARY KEY (`id`),
  -- A courier is asked about an order at most once.
  UNIQUE KEY `uq_offers_order_courier` (`order_id`, `courier_id`),
  KEY `idx_offers_open_expiry` (`status`, `expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- One row per courier that has an open offer or an assignment. The primary key is
-- what makes "a courier holds one order at a time" true under concurrency.
CREATE TABLE `courier_holds` (
  `courier_id` varchar(64) NOT NULL COMMENT 'personal data: pseudonymous courier reference',
  `order_id` varchar(64) NOT NULL,
  `offer_id` char(36) NOT NULL,
  PRIMARY KEY (`courier_id`),
  KEY `idx_courier_holds_order` (`order_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `outbox` (
  `id` char(36) NOT NULL,
  `event_type` varchar(100) NOT NULL,
  `aggregate_id` varchar(64) NOT NULL,
  `payload` json NOT NULL COMMENT 'personal data: courier reference and pickup location',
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
