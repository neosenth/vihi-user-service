-- App update policy (server-authoritative), one row per platform.
-- Read publicly via UserService.GetAppConfig; managed by staff via admin-service.
CREATE TABLE IF NOT EXISTS app_update_policies (
    platform                          TEXT PRIMARY KEY,
    min_build                         BIGINT      NOT NULL DEFAULT 0,
    latest_build                      BIGINT      NOT NULL DEFAULT 0,
    latest_version_label              TEXT        NOT NULL DEFAULT '',
    store_url                         TEXT        NOT NULL DEFAULT '',
    message                           TEXT        NOT NULL DEFAULT '',
    force_update                      BOOLEAN     NOT NULL DEFAULT FALSE,
    shorebird_enabled                 BOOLEAN     NOT NULL DEFAULT TRUE,
    block_shorebird_when_store_update BOOLEAN     NOT NULL DEFAULT TRUE,
    patch_beta_rollout_percent        INTEGER     NOT NULL DEFAULT 0,
    check_interval_minutes            INTEGER     NOT NULL DEFAULT 15,
    updated_at                        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by                        TEXT        NOT NULL DEFAULT '',
    CONSTRAINT app_update_policies_platform_chk CHECK (platform IN ('ios', 'android'))
);

-- Seed both platforms with safe no-op defaults (min/latest = 0 => directive NONE
-- until staff configure real builds + store URLs via the admin panel).
INSERT INTO app_update_policies (platform) VALUES ('ios'), ('android')
    ON CONFLICT (platform) DO NOTHING;
