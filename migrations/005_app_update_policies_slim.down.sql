-- Restore the removed columns (data is not recoverable; defaults reapplied).
ALTER TABLE app_update_policies
    ADD COLUMN IF NOT EXISTS latest_version_label              TEXT    NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS store_url                         TEXT    NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS message                           TEXT    NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS shorebird_enabled                 BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS block_shorebird_when_store_update BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS patch_beta_rollout_percent        INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS check_interval_minutes            INTEGER NOT NULL DEFAULT 15;
