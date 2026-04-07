CREATE TABLE IF NOT EXISTS user_discovery_settings (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    show_only_nearby_gigs BOOLEAN NOT NULL DEFAULT FALSE,
    gig_radius_km INTEGER NOT NULL DEFAULT 50,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TRIGGER update_user_discovery_settings_updated_at
    BEFORE UPDATE ON user_discovery_settings
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
