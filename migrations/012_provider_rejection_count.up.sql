-- Provider application rejection tracking: how many times a become-a-pro
-- application has been rejected by an admin. Drives the console's history hint
-- and lets the app distinguish a first rejection from a repeat offender. The
-- REJECTED / BLOCKED lifecycle states reuse the existing free-form status column
-- (no enum). Additive; existing rows default to 0.
ALTER TABLE provider_profiles
    ADD COLUMN IF NOT EXISTS rejection_count INT NOT NULL DEFAULT 0;
