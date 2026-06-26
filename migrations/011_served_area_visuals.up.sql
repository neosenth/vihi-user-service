-- Served-area visuals: city-card display fields for the app's first-launch
-- location picker (admin-authored via AdminCatalogService served-area CMS).
ALTER TABLE served_areas
    ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS image_url    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS tagline      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS sort_order   INTEGER NOT NULL DEFAULT 0;

-- Backfill display_name from the existing city name for already-seeded rows.
UPDATE served_areas SET display_name = city WHERE display_name = '';
