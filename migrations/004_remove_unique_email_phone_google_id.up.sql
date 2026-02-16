-- Migration: Remove UNIQUE constraints from users.email, users.phone, users.google_id
-- Uniqueness is enforced in application code (Register, SetEmail, SetPhone, GoogleAuth, LinkGoogleID).
-- This avoids errors when columns are NULL or empty.

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_email_key;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_phone_key;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_google_id_key;
