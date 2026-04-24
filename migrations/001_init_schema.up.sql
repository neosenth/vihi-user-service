-- ============================================================================
-- User Service: Initial Schema Migration
-- ============================================================================
-- Reset-ready schema for vihi-user-service after migration history squash.
-- ============================================================================

-- Enable required extensions (conditional based on permission)
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_user WHERE usename = current_user AND usesuper = true) THEN
        CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
        CREATE EXTENSION IF NOT EXISTS pgcrypto;
        CREATE EXTENSION IF NOT EXISTS pg_trgm;
    ELSE
        IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'uuid-ossp') THEN
             RAISE EXCEPTION 'Extension "uuid-ossp" is required before running user init schema as user %.', current_user;
        END IF;
        IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pgcrypto') THEN
             RAISE EXCEPTION 'Extension "pgcrypto" is required before running user init schema as user %.', current_user;
        END IF;
        IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm') THEN
            RAISE EXCEPTION 'Extension "pg_trgm" is required before running user init schema as user %.', current_user;
        END IF;
    END IF;
END $$;

-- ============================================================================
-- Users Table
-- ============================================================================
CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username VARCHAR(50) UNIQUE NOT NULL,
    email VARCHAR(255) UNIQUE,                          -- Nullable for phone-only users
    phone VARCHAR(20) UNIQUE,
    password_hash VARCHAR(255),                         -- Nullable for OAuth/phone users
    avatar_url TEXT,
    bio TEXT,
    auth_provider VARCHAR(20) DEFAULT 'local',          -- 'local', 'phone', 'google'
    google_id VARCHAR(255) UNIQUE,                      -- Google OAuth user ID
    last_username_change TIMESTAMP WITH TIME ZONE,      -- Track username changes
    username_change_count INTEGER DEFAULT 0,            -- Count of username changes
    
    -- Profile fields
    first_name VARCHAR(100),
    last_name VARCHAR(100),
    gender VARCHAR(20),                                 -- 'male', 'female', 'other', 'prefer_not_to_say'
    date_of_birth DATE,
    country VARCHAR(100),
    
    -- Role for RBAC
    role VARCHAR(20) DEFAULT 'user' NOT NULL,          -- 'user', 'admin', 'super_admin'
    
    -- Ban fields
    is_banned BOOLEAN DEFAULT FALSE NOT NULL,
    banned_until TIMESTAMP WITH TIME ZONE,
    ban_reason TEXT,
    banned_at TIMESTAMP WITH TIME ZONE,
    banned_by UUID REFERENCES users(id),
    
    -- Account deletion fields
    deletion_pending BOOLEAN DEFAULT FALSE NOT NULL,
    deletion_scheduled_at TIMESTAMP WITH TIME ZONE,
    deletion_requested_at TIMESTAMP WITH TIME ZONE,
    
    -- Metadata columns (for search and features)
    verified BOOLEAN DEFAULT FALSE,
    follower_count BIGINT DEFAULT 0,
    following_count BIGINT DEFAULT 0,
    
    -- Timestamps
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    
    -- Constraints
    CONSTRAINT check_valid_role CHECK (role IN ('user', 'admin', 'super_admin'))
);

-- User indexes
CREATE INDEX idx_users_email ON users(email);
CREATE INDEX idx_users_username ON users(username);
CREATE INDEX idx_users_phone ON users(phone);
CREATE INDEX idx_users_google_id ON users(google_id);
CREATE INDEX idx_users_auth_provider ON users(auth_provider);
CREATE INDEX idx_users_country ON users(country);
CREATE INDEX idx_users_role ON users(role);
CREATE INDEX idx_users_is_banned ON users(is_banned) WHERE is_banned = TRUE;
CREATE INDEX idx_users_deletion_pending ON users(deletion_pending) WHERE deletion_pending = TRUE;
CREATE INDEX idx_users_verified ON users(verified) WHERE verified = TRUE;
CREATE INDEX idx_users_follower_count ON users(follower_count DESC);
CREATE INDEX IF NOT EXISTS idx_users_banned_by ON users(banned_by) WHERE banned_by IS NOT NULL;

-- ============================================================================
-- Full-Text Search Indexes for Users
-- ============================================================================

-- Full-text search index for username, first_name, last_name, and bio combined
CREATE INDEX IF NOT EXISTS idx_users_search_fts ON users 
USING gin(to_tsvector('english', 
    COALESCE(username, '') || ' ' || 
    COALESCE(first_name, '') || ' ' || 
    COALESCE(last_name, '') || ' ' ||
    COALESCE(bio, '')
));

-- Separate full-text index for username (most common search)
CREATE INDEX IF NOT EXISTS idx_users_username_fts ON users 
USING gin(to_tsvector('english', username));

-- Full-text index for bio (for content-based search)
CREATE INDEX IF NOT EXISTS idx_users_bio_fts ON users 
USING gin(to_tsvector('english', COALESCE(bio, ''))) 
WHERE bio IS NOT NULL;

-- ============================================================================
-- Trigram Indexes for Users (for better ILIKE performance)
-- ============================================================================

-- Trigram index for username (enables fast prefix and partial matching)
CREATE INDEX IF NOT EXISTS idx_users_username_trgm ON users 
USING gin(username gin_trgm_ops);

-- Trigram index for first_name and last_name combined
CREATE INDEX IF NOT EXISTS idx_users_name_trgm ON users 
USING gin((COALESCE(first_name, '') || ' ' || COALESCE(last_name, '')) gin_trgm_ops)
WHERE first_name IS NOT NULL OR last_name IS NOT NULL;

-- Trigram index for bio
CREATE INDEX IF NOT EXISTS idx_users_bio_trgm ON users 
USING gin(bio gin_trgm_ops)
WHERE bio IS NOT NULL;

-- ============================================================================
-- Composite Indexes for Common Query Patterns
-- ============================================================================

-- Index for search with role filtering
CREATE INDEX IF NOT EXISTS idx_users_search_role ON users(role, username)
WHERE role IS NOT NULL;

-- Index for search with auth_provider filtering
CREATE INDEX IF NOT EXISTS idx_users_search_auth_provider ON users(auth_provider, username)
WHERE auth_provider IS NOT NULL;

-- Index for case-insensitive username search
CREATE INDEX IF NOT EXISTS idx_users_username_lower ON users(LOWER(username));

-- ============================================================================
-- Sessions Table
-- ============================================================================
CREATE TABLE IF NOT EXISTS sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token VARCHAR(500) UNIQUE NOT NULL,
    refresh_token VARCHAR(500) UNIQUE NOT NULL,
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    device_id VARCHAR(255),                             -- Device identifier
    device_name VARCHAR(255),                           -- Human-readable device name
    ip_address VARCHAR(45),                             -- IPv4 or IPv6
    user_agent TEXT,                                    -- Browser/app user agent
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- Session indexes
CREATE INDEX idx_sessions_user_id ON sessions(user_id);
CREATE INDEX idx_sessions_token ON sessions(token);
CREATE INDEX idx_sessions_refresh_token ON sessions(refresh_token);
CREATE INDEX idx_sessions_expires_at ON sessions(expires_at);
CREATE INDEX idx_sessions_device_id ON sessions(device_id);

-- ============================================================================
-- Follows Table
-- ============================================================================
CREATE TABLE IF NOT EXISTS follows (
    follower_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    following_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (follower_id, following_id),
    CHECK (follower_id != following_id)
);

-- Follow indexes
CREATE INDEX idx_follows_follower_id ON follows(follower_id);
CREATE INDEX idx_follows_following_id ON follows(following_id);

-- ============================================================================
-- User Blocks Table
-- ============================================================================
CREATE TABLE IF NOT EXISTS user_blocks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    blocker_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    blocked_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(blocker_id, blocked_id)
);

-- Block indexes
CREATE INDEX idx_user_blocks_blocker_id ON user_blocks(blocker_id);
CREATE INDEX idx_user_blocks_blocked_id ON user_blocks(blocked_id);

-- ============================================================================
-- OTPs Table (User-bound)
-- ============================================================================
CREATE TABLE IF NOT EXISTS otps (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code VARCHAR(10) NOT NULL,
    type VARCHAR(50) NOT NULL,                          -- 'email_verification', 'phone_verification', 'password_reset', 'two_factor'
    channel VARCHAR(20) NOT NULL,                       -- 'email', 'sms'
    metadata JSONB,                                     -- Additional context like new_email, new_phone, etc.
    attempts INT DEFAULT 0,                             -- Track verification attempts
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    verified_at TIMESTAMP WITH TIME ZONE,
    last_sent_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- OTP indexes
CREATE INDEX idx_otps_user_id ON otps(user_id);
CREATE INDEX idx_otps_code ON otps(code);
CREATE INDEX idx_otps_expires_at ON otps(expires_at);
CREATE INDEX idx_otps_user_type ON otps(user_id, type);

-- ============================================================================
-- Phone Login OTPs Table
-- ============================================================================
-- Separate table for pre-registration phone OTP login (user may not exist yet)
CREATE TABLE IF NOT EXISTS phone_login_otps (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    phone VARCHAR(20) NOT NULL,
    code VARCHAR(10) NOT NULL,
    attempts INTEGER DEFAULT 0,                         -- Track verification attempts
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    verified_at TIMESTAMP WITH TIME ZONE,
    last_sent_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- Phone login OTP indexes
CREATE INDEX idx_phone_login_otps_phone ON phone_login_otps(phone);
CREATE INDEX idx_phone_login_otps_expires_at ON phone_login_otps(expires_at);

-- ============================================================================
-- GLOBAL PRESENCE
-- ============================================================================

CREATE TABLE IF NOT EXISTS user_presence_settings (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    show_activity_status BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_presence_state (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    last_active_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_user_presence_state_last_active_at
    ON user_presence_state (last_active_at DESC);

CREATE TABLE IF NOT EXISTS user_discovery_settings (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    show_only_nearby_gigs BOOLEAN NOT NULL DEFAULT FALSE,
    gig_radius_km INTEGER NOT NULL DEFAULT 50,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- ============================================================================
-- SUPPORT TICKETS
-- ============================================================================

CREATE TABLE IF NOT EXISTS support_tickets (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title VARCHAR(200) NOT NULL,
    description TEXT NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'open',
    app_version VARCHAR(50),
    platform VARCHAR(20),
    locale VARCHAR(20),
    entry_point VARCHAR(100),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS support_ticket_attachments (
    id UUID PRIMARY KEY,
    ticket_id UUID NOT NULL REFERENCES support_tickets(id) ON DELETE CASCADE,
    sort_order INT NOT NULL,
    media_url TEXT NOT NULL,
    media_kind VARCHAR(10) NOT NULL,
    content_type VARCHAR(100) NOT NULL,
    original_filename VARCHAR(255) NOT NULL,
    file_size BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_support_tickets_user_created_at
    ON support_tickets (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_support_tickets_status_created_at
    ON support_tickets (status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_support_ticket_attachments_ticket_sort
    ON support_ticket_attachments (ticket_id, sort_order);

-- ============================================================================
-- Triggers
-- ============================================================================

-- Function to auto-update updated_at column
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = CURRENT_TIMESTAMP;
    RETURN NEW;
END;
$$ language 'plpgsql';

-- Apply trigger to users table
CREATE TRIGGER update_users_updated_at 
    BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

-- Apply trigger to sessions table
CREATE TRIGGER update_sessions_updated_at 
    BEFORE UPDATE ON sessions
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_user_presence_settings_updated_at
    BEFORE UPDATE ON user_presence_settings
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_user_presence_state_updated_at
    BEFORE UPDATE ON user_presence_state
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_user_discovery_settings_updated_at
    BEFORE UPDATE ON user_discovery_settings
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_support_tickets_updated_at
    BEFORE UPDATE ON support_tickets
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

-- ============================================================================
-- Follower Count Maintenance Triggers
-- ============================================================================

-- Function to update follower and following counts
CREATE OR REPLACE FUNCTION update_follower_counts()
RETURNS TRIGGER AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        -- Increment follower_count for the user being followed
        UPDATE users 
        SET follower_count = follower_count + 1,
            updated_at = CURRENT_TIMESTAMP
        WHERE id = NEW.following_id;
        
        -- Increment following_count for the follower
        UPDATE users 
        SET following_count = following_count + 1,
            updated_at = CURRENT_TIMESTAMP
        WHERE id = NEW.follower_id;
        
        RETURN NEW;
    ELSIF TG_OP = 'DELETE' THEN
        -- Decrement follower_count (ensure it doesn't go negative)
        UPDATE users 
        SET follower_count = GREATEST(follower_count - 1, 0),
            updated_at = CURRENT_TIMESTAMP
        WHERE id = OLD.following_id;
        
        -- Decrement following_count (ensure it doesn't go negative)
        UPDATE users 
        SET following_count = GREATEST(following_count - 1, 0),
            updated_at = CURRENT_TIMESTAMP
        WHERE id = OLD.follower_id;
        
        RETURN OLD;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

-- Trigger to automatically update counts when follows change
CREATE TRIGGER trigger_update_follower_counts
AFTER INSERT OR DELETE ON follows
FOR EACH ROW
EXECUTE FUNCTION update_follower_counts();

-- ============================================================================
-- Initialize Follower Counts for Existing Data (if any)
-- ============================================================================

-- Calculate and set follower_count and following_count for all existing users
-- Only updates users who have follows (more efficient)
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM follows LIMIT 1) THEN
        UPDATE users u
        SET follower_count = COALESCE((
            SELECT COUNT(*) FROM follows f WHERE f.following_id = u.id
        ), 0),
        following_count = COALESCE((
            SELECT COUNT(*) FROM follows f WHERE f.follower_id = u.id
        ), 0),
        updated_at = CURRENT_TIMESTAMP
        WHERE EXISTS (
            SELECT 1 FROM follows 
            WHERE following_id = u.id OR follower_id = u.id
        );
    END IF;
END $$;
