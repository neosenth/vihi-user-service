-- An imported account has no login credentials until the intended owner
-- verifies this phone through the normal phone-OTP flow.
CREATE TABLE professional_imports (
    instagram_handle TEXT PRIMARY KEY,
    user_id UUID NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    claim_phone VARCHAR(20) NOT NULL UNIQUE,
    consent_reference TEXT NOT NULL,
    created_by_staff_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    claimed_at TIMESTAMPTZ,
    CHECK (instagram_handle = lower(instagram_handle)),
    CHECK (length(consent_reference) > 0)
);
