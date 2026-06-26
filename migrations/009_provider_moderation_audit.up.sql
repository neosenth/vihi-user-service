-- Provider moderation audit: persist the last moderation reason + timestamp at
-- the source of truth (provider_profiles), so the console can show why a
-- provider was suspended/reinstated. Actor identity stays in admin-service's
-- audit log. Additive; existing rows default to NULL.
ALTER TABLE provider_profiles
    ADD COLUMN IF NOT EXISTS status_reason TEXT,
    ADD COLUMN IF NOT EXISTS moderated_at  TIMESTAMPTZ;
