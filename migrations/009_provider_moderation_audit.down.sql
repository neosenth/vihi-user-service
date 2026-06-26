ALTER TABLE provider_profiles
    DROP COLUMN IF EXISTS status_reason,
    DROP COLUMN IF EXISTS moderated_at;
