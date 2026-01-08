-- Remove email_verified and phone_verified columns
-- These are redundant since email/phone are only set after verification

ALTER TABLE users DROP COLUMN IF EXISTS email_verified;
ALTER TABLE users DROP COLUMN IF EXISTS phone_verified;

