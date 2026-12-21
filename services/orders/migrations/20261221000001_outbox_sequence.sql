-- Publish order: events of one aggregate are announced in the order they were saved,
-- not by occurred_at, which comes from the clock of whichever replica wrote the row.
-- Rows already in the table get a number in primary key order; only pending ones matter.
ALTER TABLE `outbox`
  ADD COLUMN `seq` bigint NOT NULL AUTO_INCREMENT,
  ADD UNIQUE KEY `uq_outbox_seq` (`seq`),
  DROP INDEX `idx_outbox_pending`,
  ADD KEY `idx_outbox_pending` (`published_at`, `seq`);
