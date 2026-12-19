-- Must fail lint: existing rows get no value, and on a large table the ALTER rebuilds it.
ALTER TABLE `couriers` ADD COLUMN `vehicle` varchar(20) NOT NULL;
