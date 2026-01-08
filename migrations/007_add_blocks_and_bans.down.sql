-- Drop indexes
DROP INDEX IF EXISTS idx_users_deletion_pending;
DROP INDEX IF EXISTS idx_users_is_banned;
DROP INDEX IF EXISTS idx_user_blocks_blocked_id;
DROP INDEX IF EXISTS idx_user_blocks_blocker_id;

-- Drop blocks table
DROP TABLE IF EXISTS user_blocks;

-- Remove deletion fields from users
ALTER TABLE users DROP COLUMN IF EXISTS deletion_requested_at;
ALTER TABLE users DROP COLUMN IF EXISTS deletion_scheduled_at;
ALTER TABLE users DROP COLUMN IF EXISTS deletion_pending;

-- Remove ban fields from users
ALTER TABLE users DROP COLUMN IF EXISTS banned_by;
ALTER TABLE users DROP COLUMN IF EXISTS banned_at;
ALTER TABLE users DROP COLUMN IF EXISTS ban_reason;
ALTER TABLE users DROP COLUMN IF EXISTS banned_until;
ALTER TABLE users DROP COLUMN IF EXISTS is_banned;

