-- Rollback: Re-add UNIQUE constraints on users.email, users.phone, users.google_id
-- WARNING: This will fail if duplicate values exist in any of these columns.
-- Resolve duplicates (e.g. via application or manual cleanup) before running this down migration.

ALTER TABLE users ADD CONSTRAINT users_email_key UNIQUE (email);
ALTER TABLE users ADD CONSTRAINT users_phone_key UNIQUE (phone);
ALTER TABLE users ADD CONSTRAINT users_google_id_key UNIQUE (google_id);
