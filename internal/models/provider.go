package models

import (
	"time"

	"github.com/google/uuid"
)

// Provider status values (mirror user.v1.ProviderStatus).
const (
	ProviderStatusNone       = "none"
	ProviderStatusOnboarding = "onboarding"
	ProviderStatusLive       = "live"
	ProviderStatusSuspended  = "suspended"
)

// ProviderProfile is the public provider-storefront facet of a (dual-role)
// account. Presence of a row marks a user as a provider.
type ProviderProfile struct {
	UserID                 uuid.UUID `db:"user_id"`
	Status                 string    `db:"status"` // 'none', 'onboarding', 'live', 'suspended'
	CategoryIDs            []string  `db:"category_ids"`
	ServiceAreaCity        *string   `db:"service_area_city"`
	ServiceAreaCenterLat   *float64  `db:"service_area_center_lat"`
	ServiceAreaCenterLng   *float64  `db:"service_area_center_lng"`
	ServiceAreaRadiusKm    *int32    `db:"service_area_radius_km"`
	Headline               string    `db:"headline"`
	BioLong                string    `db:"bio_long"`
	PayoutReady            bool      `db:"payout_ready"`
	CompletedBookingsCount int64     `db:"completed_bookings_count"`
	CreatedAt              time.Time `db:"created_at"`
	UpdatedAt              time.Time `db:"updated_at"`
}

// HasServiceArea reports whether the profile has a populated service area.
func (p *ProviderProfile) HasServiceArea() bool {
	if p == nil {
		return false
	}
	return p.ServiceAreaCity != nil || p.ServiceAreaCenterLat != nil ||
		p.ServiceAreaCenterLng != nil || p.ServiceAreaRadiusKm != nil
}

// ServicePackage is a single offering a provider sells.
type ServicePackage struct {
	ID          uuid.UUID `db:"id"`
	ProviderID  uuid.UUID `db:"provider_id"`
	CategoryID  string    `db:"category_id"`
	Title       string    `db:"title"`
	Description string    `db:"description"`
	PriceMinor  int64     `db:"price_minor"`
	Currency    string    `db:"currency"`
	Duration    string    `db:"duration"`
	Active      bool      `db:"active"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

// SavedProvider is a client's bookmark of a provider.
type SavedProvider struct {
	UserID     uuid.UUID `db:"user_id"`
	ProviderID uuid.UUID `db:"provider_id"`
	CreatedAt  time.Time `db:"created_at"`
}

// ClientAddress is a client's saved delivery/service address.
type ClientAddress struct {
	ID        uuid.UUID `db:"id"`
	UserID    uuid.UUID `db:"user_id"`
	Label     string    `db:"label"`
	Line1     string    `db:"line1"`
	Area      string    `db:"area"`
	City      string    `db:"city"`
	Lat       *float64  `db:"lat"`
	Lng       *float64  `db:"lng"`
	IsDefault bool      `db:"is_default"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}
