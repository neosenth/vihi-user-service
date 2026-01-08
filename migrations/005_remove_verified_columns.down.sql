-- Restore email_verified and phone_verified columns
-- Default to true for existing users since their email/phone was already verified

ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified BOOLEAN DEFAULT true;
ALTER TABLE users ADD COLUMN IF NOT EXISTS phone_verified BOOLEAN DEFAULT true;

