-- Remove role column and related constraints

ALTER TABLE users DROP CONSTRAINT IF EXISTS check_valid_role;
DROP INDEX IF EXISTS idx_users_role;
ALTER TABLE users DROP COLUMN IF EXISTS role;

