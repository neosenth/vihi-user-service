-- Rollback: Remove performance indexes
-- Created: 2026-02-05
-- Note: Not using CONCURRENTLY as it cannot run inside a transaction.

-- Session indexes
DROP INDEX IF EXISTS idx_sessions_user_id_created_at;
DROP INDEX IF EXISTS idx_sessions_expires_at;

-- OTP indexes
DROP INDEX IF EXISTS idx_otps_user_type_created;
DROP INDEX IF EXISTS idx_otps_expires_at;

-- Phone OTP indexes
DROP INDEX IF EXISTS idx_phone_otps_phone_created;
DROP INDEX IF EXISTS idx_phone_otps_expires_at;

-- User blocks indexes
DROP INDEX IF EXISTS idx_user_blocks_blocker_blocked;
DROP INDEX IF EXISTS idx_user_blocks_blocked_blocker;
