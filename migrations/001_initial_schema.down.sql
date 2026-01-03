DROP TRIGGER IF EXISTS update_sessions_updated_at ON sessions;
DROP TRIGGER IF EXISTS update_users_updated_at ON users;
DROP FUNCTION IF EXISTS update_updated_at_column();
DROP TABLE IF EXISTS otps;
DROP TABLE IF EXISTS follows;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;

