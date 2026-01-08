-- Remove indexes
DROP INDEX IF EXISTS idx_otps_expires_at;
DROP INDEX IF EXISTS idx_otps_user_type;

-- Remove added columns
ALTER TABLE otps DROP COLUMN IF EXISTS last_sent_at;
ALTER TABLE otps DROP COLUMN IF EXISTS attempts;
ALTER TABLE otps DROP COLUMN IF EXISTS metadata;

