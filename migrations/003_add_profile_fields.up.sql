-- Add profile fields to users table
ALTER TABLE users
ADD COLUMN first_name VARCHAR(100),
ADD COLUMN last_name VARCHAR(100),
ADD COLUMN gender VARCHAR(20),           -- 'male', 'female', 'other', 'prefer_not_to_say'
ADD COLUMN date_of_birth DATE,
ADD COLUMN country VARCHAR(100);

-- Index for country (useful for filtering/analytics)
CREATE INDEX idx_users_country ON users(country);

