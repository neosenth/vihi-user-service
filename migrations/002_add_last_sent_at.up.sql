-- Add last_sent_at column to track when OTP was last sent (for cooldown)
ALTER TABLE phone_login_otps
ADD COLUMN last_sent_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP;

-- Update existing records to set last_sent_at = created_at
UPDATE phone_login_otps SET last_sent_at = created_at;

