-- Rollback trigram indexes for user search
DROP INDEX IF EXISTS idx_users_username_gin_trgm;
DROP INDEX IF EXISTS idx_users_first_name_gin_trgm;
DROP INDEX IF EXISTS idx_users_last_name_gin_trgm;
