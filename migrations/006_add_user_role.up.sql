-- Add role column to users table for RBAC
-- Roles: 'user' (default), 'admin', 'super_admin'

ALTER TABLE users ADD COLUMN IF NOT EXISTS role VARCHAR(20) DEFAULT 'user' NOT NULL;

-- Create index for role lookups (e.g., listing all admins)
CREATE INDEX IF NOT EXISTS idx_users_role ON users(role);

-- Add constraint to ensure valid roles
ALTER TABLE users ADD CONSTRAINT check_valid_role 
    CHECK (role IN ('user', 'admin', 'super_admin'));

