-- Migration: Add performance indexes for rate limiting and cleanup queries
-- Created: 2026-02-05
-- Note: Not using CONCURRENTLY as it cannot run inside a transaction.
--       For large tables in production, consider running these manually outside migrations.

-- ============================================================================
-- Session Performance Indexes
-- ============================================================================

-- Index for counting sessions per user (used in session limit enforcement)
-- This composite index is optimal for: SELECT COUNT(*) FROM sessions WHERE user_id = $1
CREATE INDEX IF NOT EXISTS idx_sessions_user_id_created_at 
ON sessions(user_id, created_at DESC);

-- Index for cleaning up expired sessions efficiently
-- Enables fast: DELETE FROM sessions WHERE expires_at < NOW()
CREATE INDEX IF NOT EXISTS idx_sessions_expires_at 
ON sessions(expires_at) WHERE expires_at IS NOT NULL;

-- ============================================================================
-- OTP Performance Indexes  
-- ============================================================================

-- Composite index for OTP rate limiting queries
-- Optimizes: SELECT COUNT(*) FROM otps WHERE user_id = $1 AND type = $2 AND created_at > $3
CREATE INDEX IF NOT EXISTS idx_otps_user_type_created 
ON otps(user_id, type, created_at DESC);

-- Index for cleaning up expired OTPs efficiently
CREATE INDEX IF NOT EXISTS idx_otps_expires_at 
ON otps(expires_at) WHERE verified_at IS NULL;

-- ============================================================================
-- Phone Login OTP Performance Indexes
-- ============================================================================

-- Composite index for phone OTP rate limiting
-- Optimizes: SELECT COUNT(*) FROM phone_login_otps WHERE phone = $1 AND created_at > $2
CREATE INDEX IF NOT EXISTS idx_phone_otps_phone_created 
ON phone_login_otps(phone, created_at DESC);

-- Index for cleaning up expired phone OTPs
CREATE INDEX IF NOT EXISTS idx_phone_otps_expires_at 
ON phone_login_otps(expires_at) WHERE verified_at IS NULL;

-- ============================================================================
-- User Blocks Performance Index
-- ============================================================================

-- Composite index for batch block checking (used in search filtering)
-- Optimizes the GetBlockedUserIDs query with ANY() clause
CREATE INDEX IF NOT EXISTS idx_user_blocks_blocker_blocked 
ON user_blocks(blocker_id, blocked_id);

CREATE INDEX IF NOT EXISTS idx_user_blocks_blocked_blocker 
ON user_blocks(blocked_id, blocker_id);
