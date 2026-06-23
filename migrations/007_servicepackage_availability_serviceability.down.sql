DROP TABLE IF EXISTS served_areas;

DROP INDEX IF EXISTS idx_service_packages_subcategory_active;

ALTER TABLE provider_profiles
    DROP COLUMN IF EXISTS accepting_bookings;

ALTER TABLE service_packages
    DROP COLUMN IF EXISTS subcategory_id,
    DROP COLUMN IF EXISTS perks,
    DROP COLUMN IF EXISTS duration_minutes;
ALTER TABLE service_packages ADD COLUMN IF NOT EXISTS duration VARCHAR(60) NOT NULL DEFAULT '';
