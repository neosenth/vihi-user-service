-- ============================================================================
-- User Service: Initial Schema Rollback
-- ============================================================================
-- This rollback script reverses all schema changes from the initial migration
-- ============================================================================

-- Drop triggers
DROP TRIGGER IF EXISTS trigger_update_follower_counts ON follows;
DROP TRIGGER IF EXISTS update_sessions_updated_at ON sessions;
DROP TRIGGER IF EXISTS update_users_updated_at ON users;

-- Drop functions
DROP FUNCTION IF EXISTS update_follower_counts();
DROP FUNCTION IF EXISTS update_updated_at_column();

-- Drop indexes
DROP INDEX IF EXISTS idx_users_search_fts;
DROP INDEX IF EXISTS idx_users_username_fts;
DROP INDEX IF EXISTS idx_users_bio_fts;
DROP INDEX IF EXISTS idx_users_username_trgm;
DROP INDEX IF EXISTS idx_users_name_trgm;
DROP INDEX IF EXISTS idx_users_bio_trgm;
DROP INDEX IF EXISTS idx_users_search_role;
DROP INDEX IF EXISTS idx_users_search_auth_provider;
DROP INDEX IF EXISTS idx_users_username_lower;
DROP INDEX IF EXISTS idx_users_follower_count;
DROP INDEX IF EXISTS idx_users_verified;
DROP INDEX IF EXISTS idx_users_deletion_pending;
DROP INDEX IF EXISTS idx_users_is_banned;
DROP INDEX IF EXISTS idx_users_role;
DROP INDEX IF EXISTS idx_users_country;
DROP INDEX IF EXISTS idx_users_auth_provider;
DROP INDEX IF EXISTS idx_users_google_id;
DROP INDEX IF EXISTS idx_users_phone;
DROP INDEX IF EXISTS idx_users_username;
DROP INDEX IF EXISTS idx_users_email;

DROP INDEX IF EXISTS idx_sessions_device_id;
DROP INDEX IF EXISTS idx_sessions_expires_at;
DROP INDEX IF EXISTS idx_sessions_refresh_token;
DROP INDEX IF EXISTS idx_sessions_token;
DROP INDEX IF EXISTS idx_sessions_user_id;

DROP INDEX IF EXISTS idx_follows_following_id;
DROP INDEX IF EXISTS idx_follows_follower_id;

DROP INDEX IF EXISTS idx_user_blocks_blocked_id;
DROP INDEX IF EXISTS idx_user_blocks_blocker_id;

DROP INDEX IF EXISTS idx_otps_user_type;
DROP INDEX IF EXISTS idx_otps_expires_at;
DROP INDEX IF EXISTS idx_otps_code;
DROP INDEX IF EXISTS idx_otps_user_id;

DROP INDEX IF EXISTS idx_phone_login_otps_expires_at;
DROP INDEX IF EXISTS idx_phone_login_otps_phone;

-- Drop tables (in reverse dependency order)
DROP TABLE IF EXISTS phone_login_otps;
DROP TABLE IF EXISTS otps;
DROP TABLE IF EXISTS user_blocks;
DROP TABLE IF EXISTS follows;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;

-- Note: Extensions are not dropped (may be used by other tables)
-- DROP EXTENSION IF EXISTS pg_trgm;
-- DROP EXTENSION IF EXISTS "uuid-ossp";
