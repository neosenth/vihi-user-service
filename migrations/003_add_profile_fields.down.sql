-- Remove profile fields from users table
DROP INDEX IF EXISTS idx_users_country;

ALTER TABLE users
DROP COLUMN IF EXISTS first_name,
DROP COLUMN IF EXISTS last_name,
DROP COLUMN IF EXISTS gender,
DROP COLUMN IF EXISTS date_of_birth,
DROP COLUMN IF EXISTS country;

