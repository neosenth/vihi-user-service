ALTER TABLE served_areas
    DROP COLUMN IF EXISTS display_name,
    DROP COLUMN IF EXISTS image_url,
    DROP COLUMN IF EXISTS tagline,
    DROP COLUMN IF EXISTS sort_order;
