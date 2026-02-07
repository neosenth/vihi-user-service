-- Migration: Add GIN trigram indexes for fuzzy user search
-- Requires: pg_trgm extension (already enabled in 001_init_schema.up.sql)
-- These indexes support similarity() and % operator for typo-tolerant search.

-- GIN index on username for trigram similarity search
CREATE INDEX IF NOT EXISTS idx_users_username_gin_trgm
ON users USING GIN (username gin_trgm_ops);

-- GIN index on first_name for trigram similarity search
CREATE INDEX IF NOT EXISTS idx_users_first_name_gin_trgm
ON users USING GIN (first_name gin_trgm_ops);

-- GIN index on last_name for trigram similarity search
CREATE INDEX IF NOT EXISTS idx_users_last_name_gin_trgm
ON users USING GIN (last_name gin_trgm_ops);
