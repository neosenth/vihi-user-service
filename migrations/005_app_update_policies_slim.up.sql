-- Slim app_update_policies down to the knobs that actually drive the directive
-- (min_build, latest_build, force_update). The removed delivery/cosmetic fields
-- are now server-side constants in GetAppConfig (shorebird stays enabled; iOS
-- self-discovers the store URL via the App Store lookup).
ALTER TABLE app_update_policies
    DROP COLUMN IF EXISTS latest_version_label,
    DROP COLUMN IF EXISTS store_url,
    DROP COLUMN IF EXISTS message,
    DROP COLUMN IF EXISTS shorebird_enabled,
    DROP COLUMN IF EXISTS block_shorebird_when_store_update,
    DROP COLUMN IF EXISTS patch_beta_rollout_percent,
    DROP COLUMN IF EXISTS check_interval_minutes;
