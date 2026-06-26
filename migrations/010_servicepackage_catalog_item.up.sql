-- Link a provider's service package to an admin-curated standardized
-- booking.v1 CatalogItem (Phase 3). NULL = free-form package (legacy behaviour).
-- The id references catalog_items in booking-service (cross-service, so no FK).
ALTER TABLE service_packages
    ADD COLUMN IF NOT EXISTS catalog_item_id UUID NULL;

CREATE INDEX IF NOT EXISTS idx_service_packages_catalog_item
    ON service_packages (catalog_item_id);
