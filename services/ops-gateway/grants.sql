-- The two MySQL accounts of the ops gateway (docs/adr/0023-ops-gateway.md). Applied as root after
-- the migrations of orders, dispatch and the gateway, by platform/lite/ops-gateway-init.sh with the
-- placeholders replaced, and by the adapter tests. Safe to run again.
--
-- ops_reader reads, by column, what the operations need and nothing else: not an order's
-- idempotency key, not the payload of any event (it holds the customer's data in clear), not the
-- queue and bookkeeping tables, not a courier's pickup coordinates. It has no privilege to change
-- anything, so a bug or an injected question cannot write.
CREATE USER IF NOT EXISTS 'ops_reader'@'%' IDENTIFIED BY '__OPS_READER_PASSWORD__';
ALTER USER 'ops_reader'@'%' IDENTIFIED BY '__OPS_READER_PASSWORD__';
REVOKE ALL PRIVILEGES, GRANT OPTION FROM 'ops_reader'@'%';
GRANT SELECT (id, shop_id, customer_id, pickup_lat, pickup_lng, dropoff_lat, dropoff_lng, city, state, cancel_reason, cancelled_with_cost, created_at, updated_at)
  ON `recadia`.`orders` TO 'ops_reader'@'%';
GRANT SELECT (event_type, aggregate_id, occurred_at)
  ON `recadia`.`outbox` TO 'ops_reader'@'%';
GRANT SELECT (id, city, state, courier_id, accepted_at, first_offer_at, first_offer_outcome)
  ON `recadia_dispatch`.`dispatch_orders` TO 'ops_reader'@'%';
GRANT SELECT (id, order_id, courier_id, status, created_at, expires_at)
  ON `recadia_dispatch`.`offers` TO 'ops_reader'@'%';

-- ops_audit adds to the audit log and cannot read, change or delete a row of it.
CREATE USER IF NOT EXISTS 'ops_audit'@'%' IDENTIFIED BY '__OPS_AUDIT_PASSWORD__';
ALTER USER 'ops_audit'@'%' IDENTIFIED BY '__OPS_AUDIT_PASSWORD__';
REVOKE ALL PRIVILEGES, GRANT OPTION FROM 'ops_audit'@'%';
GRANT INSERT ON `recadia_ops`.`audit_log` TO 'ops_audit'@'%';
