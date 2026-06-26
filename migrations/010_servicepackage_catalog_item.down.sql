DROP INDEX IF EXISTS idx_service_packages_catalog_item;
ALTER TABLE service_packages DROP COLUMN IF EXISTS catalog_item_id;
