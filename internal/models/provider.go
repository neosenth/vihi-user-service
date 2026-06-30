package models

import (
	"time"

	"github.com/google/uuid"
)

// Provider status values (mirror user.v1.ProviderStatus).
const (
	ProviderStatusNone          = "none"
	ProviderStatusOnboarding    = "onboarding" // profile incomplete OR not yet submitted
	ProviderStatusPendingReview = "pending"    // complete + identity-verified + submitted; awaiting admin approval
	ProviderStatusLive          = "live"
	ProviderStatusSuspended     = "suspended"
	ProviderStatusRejected      = "rejected" // admin rejected; user MAY edit & resubmit
	ProviderStatusBlocked       = "blocked"  // admin barred the user from (re)applying; reversible via unblock
)

// ProviderProfile is the public provider-storefront facet of a (dual-role)
// account. Presence of a row marks a user as a provider.
type ProviderProfile struct {
	UserID                 uuid.UUID  `db:"user_id"`
	Status                 string     `db:"status"` // 'none', 'onboarding', 'live', 'suspended'
	CategoryIDs            []string   `db:"category_ids"`
	ServiceAreaCity        *string    `db:"service_area_city"`
	ServiceAreaCenterLat   *float64   `db:"service_area_center_lat"`
	ServiceAreaCenterLng   *float64   `db:"service_area_center_lng"`
	ServiceAreaRadiusKm    *int32     `db:"service_area_radius_km"`
	Headline               string     `db:"headline"`
	BioLong                string     `db:"bio_long"`
	PayoutReady            bool       `db:"payout_ready"`
	CompletedBookingsCount int64      `db:"completed_bookings_count"`
	AcceptingBookings      bool       `db:"accepting_bookings"`
	StatusReason           *string    `db:"status_reason"`   // last moderation reason
	ModeratedAt            *time.Time `db:"moderated_at"`
	RejectionCount         int32      `db:"rejection_count"` // how many times the application was rejected
	CreatedAt              time.Time  `db:"created_at"`
	UpdatedAt              time.Time  `db:"updated_at"`
}

// HasServiceArea reports whether the profile has a populated service area.
func (p *ProviderProfile) HasServiceArea() bool {
	if p == nil {
		return false
	}
	return p.ServiceAreaCity != nil || p.ServiceAreaCenterLat != nil ||
		p.ServiceAreaCenterLng != nil || p.ServiceAreaRadiusKm != nil
}

// ServicePackage is a single pro-set, pro-priced offering. The platform owns
// only the taxonomy (category_id / subcategory_id); the pro sets price,
// duration and perks.
type ServicePackage struct {
	ID              uuid.UUID `db:"id"`
	ProviderID      uuid.UUID `db:"provider_id"`
	CategoryID      string    `db:"category_id"`
	SubcategoryID   string    `db:"subcategory_id"`
	Title           string    `db:"title"`
	Description     string    `db:"description"`
	PriceMinor      int64     `db:"price_minor"`
	Currency        string    `db:"currency"`
	DurationMinutes int32     `db:"duration_minutes"`
	Perks           []string  `db:"perks"`
	Active          bool      `db:"active"`
	// CatalogItemID links this package to an admin-curated booking.v1 CatalogItem
	// (standardized package-type/combo). Nil = free-form package.
	CatalogItemID *string   `db:"catalog_item_id"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

// ServedArea is a backend-controlled serviceability coverage area (a city
// centre + radius). Booking is allowed only when an address falls inside an
// active area.
type ServedArea struct {
	ID          uuid.UUID `db:"id"`
	City        string    `db:"city"`
	CenterLat   float64   `db:"center_lat"`
	CenterLng   float64   `db:"center_lng"`
	RadiusKm    int32     `db:"radius_km"`
	Active      bool      `db:"active"`
	DisplayName string    `db:"display_name"`
	ImageURL    string    `db:"image_url"`
	Tagline     string    `db:"tagline"`
	SortOrder   int32     `db:"sort_order"`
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
