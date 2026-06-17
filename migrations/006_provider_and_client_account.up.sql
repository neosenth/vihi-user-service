-- ============================================================================
-- CELEBRATIONS PIVOT: PROVIDER + CLIENT-ACCOUNT TABLES
-- ============================================================================
-- user-service owns these tables. category_id is a plain cross-service
-- reference to gig-service's service_categories (NO cross-DB FK).

-- Provider storefront facet on a (dual-role) account. One profile per user.
CREATE TABLE IF NOT EXISTS provider_profiles (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    status VARCHAR(20) NOT NULL DEFAULT 'onboarding',     -- 'none', 'onboarding', 'live', 'suspended'
    category_ids TEXT[] NOT NULL DEFAULT '{}',            -- cross-service refs to gig service_categories
    service_area_city VARCHAR(120),
    service_area_center_lat DOUBLE PRECISION,
    service_area_center_lng DOUBLE PRECISION,
    service_area_radius_km INTEGER,
    headline VARCHAR(160) NOT NULL DEFAULT '',
    bio_long TEXT NOT NULL DEFAULT '',
    payout_ready BOOLEAN NOT NULL DEFAULT FALSE,
    completed_bookings_count BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_provider_profiles_status
    ON provider_profiles (status);

-- Service packages a provider offers.
CREATE TABLE IF NOT EXISTS service_packages (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    category_id TEXT NOT NULL,                            -- cross-service ref to gig service_categories
    title VARCHAR(160) NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    price_minor BIGINT NOT NULL DEFAULT 0,
    currency VARCHAR(8) NOT NULL DEFAULT '',
    duration VARCHAR(60) NOT NULL DEFAULT '',
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_service_packages_provider_id
    ON service_packages (provider_id, created_at DESC);

-- Providers a client has saved/bookmarked.
CREATE TABLE IF NOT EXISTS saved_providers (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, provider_id)
);

CREATE INDEX IF NOT EXISTS idx_saved_providers_user_id
    ON saved_providers (user_id, created_at DESC);

-- Client delivery/service addresses.
CREATE TABLE IF NOT EXISTS client_addresses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    label VARCHAR(60) NOT NULL DEFAULT '',
    line1 VARCHAR(255) NOT NULL DEFAULT '',
    area VARCHAR(120) NOT NULL DEFAULT '',
    city VARCHAR(120) NOT NULL DEFAULT '',
    lat DOUBLE PRECISION,
    lng DOUBLE PRECISION,
    is_default BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_client_addresses_user_id
    ON client_addresses (user_id, created_at DESC);
