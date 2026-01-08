-- Add metadata, attempts, and last_sent_at fields to otps table
-- Metadata (JSONB) can store additional context like new_email, new_phone, etc.

ALTER TABLE otps ADD COLUMN IF NOT EXISTS metadata JSONB;
ALTER TABLE otps ADD COLUMN IF NOT EXISTS attempts INT DEFAULT 0;
ALTER TABLE otps ADD COLUMN IF NOT EXISTS last_sent_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP;

-- Index for looking up OTPs by user and type
CREATE INDEX IF NOT EXISTS idx_otps_user_type ON otps(user_id, type);

-- Index for cleanup of expired OTPs
CREATE INDEX IF NOT EXISTS idx_otps_expires_at ON otps(expires_at);

