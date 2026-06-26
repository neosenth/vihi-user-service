package service

import "context"

// CatalogItemCaps is the subset of an admin-curated booking.v1 CatalogItem that
// user-service needs to validate a provider package against (price caps +
// defaults). Resolved over the wire from booking-service.
type CatalogItemCaps struct {
	ID                     string
	Name                   string
	MinPriceMinor          int64
	MaxPriceMinor          int64
	DefaultDurationMinutes int32
	Active                 bool
}

// CatalogItemResolver resolves a catalog item by id for price-cap validation.
// Implemented by the booking-service client. When the resolver is nil (not
// wired) or its lookup errors (booking unreachable), validation is skipped so
// package management never hard-depends on booking-service availability —
// caps are advisory in that degraded case, hard-enforced otherwise.
type CatalogItemResolver interface {
	// GetCatalogItem returns the item, or (nil, nil) when no item has that id.
	GetCatalogItem(ctx context.Context, id string) (*CatalogItemCaps, error)
}

// SetCatalogItemResolver wires the booking-service catalog resolver. Kept as a
// setter so existing NewUserService callers and tests don't need to change.
func (s *UserService) SetCatalogItemResolver(r CatalogItemResolver) {
	s.catalogResolver = r
}
