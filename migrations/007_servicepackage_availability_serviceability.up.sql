-- Lumé beauty pivot: pro-set ServicePackage (subcategory + duration_minutes +
-- perks), provider booking-availability toggle, and backend-controlled
-- serviceability (served_areas). Dev only; destructive, no backfill.

ALTER TABLE service_packages
    ADD COLUMN IF NOT EXISTS subcategory_id   TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS perks            TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS duration_minutes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE service_packages DROP COLUMN IF EXISTS duration;

-- Core discovery query (ListProvidersForSubcategory): WHERE subcategory_id=$1
-- AND active ... ORDER BY price_minor. Index it to avoid a seq scan.
CREATE INDEX IF NOT EXISTS idx_service_packages_subcategory_active
    ON service_packages (subcategory_id, active, price_minor);

ALTER TABLE provider_profiles
    ADD COLUMN IF NOT EXISTS accepting_bookings BOOLEAN NOT NULL DEFAULT FALSE;

-- Backend-controlled coverage. Launch city is Bengaluru, but areas are config
-- rows (GPS + address checks resolved in-Go via haversine; no PostGIS here).
CREATE TABLE IF NOT EXISTS served_areas (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    city       TEXT NOT NULL,
    center_lat DOUBLE PRECISION NOT NULL,
    center_lng DOUBLE PRECISION NOT NULL,
    radius_km  INTEGER NOT NULL,
    active     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_served_areas_active ON served_areas (active);

INSERT INTO served_areas (city, center_lat, center_lng, radius_km, active)
VALUES ('Bengaluru', 12.9716, 77.5946, 30, TRUE);
