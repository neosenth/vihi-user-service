package service

import (
	"context"
	"errors"
	"log"
	"math"
	"sort"
	"strings"

	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
)

// ProviderServiceOffer is a provider + the active package they offer for a
// requested subcategory, with distance from the query point (0 when no geo was
// supplied). Built by [UserService.ListProvidersForService].
type ProviderServiceOffer struct {
	User       *models.User
	Package    *models.ServicePackage
	DistanceKm float64
}

// providerOfferQueryCap bounds the candidate rows pulled before in-Go geo
// filtering + pagination (dev-scale; no PostGIS).
const providerOfferQueryCap = 500

// ProviderProfileInput carries the editable fields of a provider profile.
type ProviderProfileInput struct {
	CategoryIDs []string
	ServiceArea *ServiceAreaInput
	Headline    string
	BioLong     string
}

// ServiceAreaInput is the editable service-area geo block.
type ServiceAreaInput struct {
	City      string
	CenterLat float64
	CenterLng float64
	RadiusKm  int32
}

func (s *UserService) requireProviderAccountDeps(ctx context.Context) error {
	if s.providerProfileRepo == nil || s.servicePackageRepo == nil ||
		s.savedProviderRepo == nil || s.clientAddressRepo == nil {
		return errutil.NewInternalError(ctx, "provider account storage is not configured")
	}
	return nil
}

// deriveProviderStatus governs the provider lifecycle for draft saves
// (BecomeProvider / UpsertProviderProfile). Promotion to PENDING_REVIEW is NO
// LONGER automatic — it happens only via the explicit, identity-verified
// SubmitProviderApplication. So a draft (new or edited) only ever lands in
// ONBOARDING here; every non-onboarding state (PENDING_REVIEW, LIVE, SUSPENDED,
// REJECTED, BLOCKED) is owned by submit/moderation and preserved across edits, so
// editing a profile never withdraws a pending review or re-gates an approved pro.
func deriveProviderStatus(current string, profile *models.ProviderProfile) string {
	switch current {
	case models.ProviderStatusPendingReview, models.ProviderStatusLive,
		models.ProviderStatusSuspended, models.ProviderStatusRejected,
		models.ProviderStatusBlocked:
		return current
	default:
		return models.ProviderStatusOnboarding
	}
}

// providerProfileComplete reports whether a draft satisfies the bar to submit:
// at least one category, a service area, and a non-empty headline. Returns the
// first missing requirement code for a precise FailedPrecondition.
func providerProfileComplete(p *models.ProviderProfile) (ok bool, missing string) {
	if len(p.CategoryIDs) == 0 {
		return false, "categories"
	}
	if !p.HasServiceArea() {
		return false, "service_area"
	}
	if strings.TrimSpace(p.Headline) == "" {
		return false, "headline"
	}
	return true, ""
}

func applyServiceArea(profile *models.ProviderProfile, area *ServiceAreaInput) {
	if area == nil {
		return
	}
	city := strings.TrimSpace(area.City)
	if city == "" && area.CenterLat == 0 && area.CenterLng == 0 && area.RadiusKm == 0 {
		// Empty service area: clear it.
		profile.ServiceAreaCity = nil
		profile.ServiceAreaCenterLat = nil
		profile.ServiceAreaCenterLng = nil
		profile.ServiceAreaRadiusKm = nil
		return
	}
	cityVal := city
	lat := area.CenterLat
	lng := area.CenterLng
	radius := area.RadiusKm
	profile.ServiceAreaCity = &cityVal
	profile.ServiceAreaCenterLat = &lat
	profile.ServiceAreaCenterLng = &lng
	profile.ServiceAreaRadiusKm = &radius
}

func normalizeCategoryIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// BecomeProvider initializes the caller's provider profile (a draft). If a
// profile already exists it is returned unchanged (idempotent). New profiles
// start ONBOARDING regardless of completeness — promotion to PENDING_REVIEW is
// the explicit, identity-verified SubmitProviderApplication step.
// payout_ready stays false (payout-account is a separate step).
func (s *UserService) BecomeProvider(ctx context.Context, userID uuid.UUID, input ProviderProfileInput) (*models.ProviderProfile, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}

	existing, err := s.providerProfileRepo.GetByUserID(ctx, userID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, errutil.ErrNotFound) {
		return nil, err
	}

	profile := &models.ProviderProfile{
		UserID:      userID,
		Status:      models.ProviderStatusOnboarding,
		CategoryIDs: normalizeCategoryIDs(input.CategoryIDs),
		Headline:    strings.TrimSpace(input.Headline),
		BioLong:     strings.TrimSpace(input.BioLong),
		PayoutReady: false,
	}
	applyServiceArea(profile, input.ServiceArea)
	profile.Status = deriveProviderStatus(models.ProviderStatusOnboarding, profile)

	return s.providerProfileRepo.Upsert(ctx, profile)
}

// UpsertProviderProfile updates the caller's provider profile (must have become a
// provider first) and re-derives status.
func (s *UserService) UpsertProviderProfile(ctx context.Context, userID uuid.UUID, input ProviderProfileInput) (*models.ProviderProfile, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}

	existing, err := s.providerProfileRepo.GetByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, errutil.ErrNotFound) {
			return nil, errutil.NewInvalidArgumentError(ctx, "not a provider; call BecomeProvider first", nil)
		}
		return nil, err
	}

	existing.CategoryIDs = normalizeCategoryIDs(input.CategoryIDs)
	existing.Headline = strings.TrimSpace(input.Headline)
	existing.BioLong = strings.TrimSpace(input.BioLong)
	// Service area is fully replaced from the input (nil input leaves it unchanged).
	if input.ServiceArea != nil {
		applyServiceArea(existing, input.ServiceArea)
	}
	existing.Status = deriveProviderStatus(existing.Status, existing)

	return s.providerProfileRepo.Upsert(ctx, existing)
}

// GetMyProviderProfile returns the caller's provider profile.
func (s *UserService) GetMyProviderProfile(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	return s.providerProfileRepo.GetByUserID(ctx, userID)
}

// SubmitProviderApplication is the explicit, identity-verified submit step. It
// promotes a complete draft to PENDING_REVIEW (also the resubmit path from
// REJECTED). It enforces, in order: the user is a provider (has a draft), is not
// BLOCKED, the profile is complete, and selfie + Aadhaar are both VERIFIED. Each
// unmet requirement returns a FailedPrecondition carrying a machine-readable
// `requirement` so the app can route the user to the missing step. The identity
// check fails CLOSED — a missing/erroring verification resolver blocks the submit.
func (s *UserService) SubmitProviderApplication(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	profile, err := s.providerProfileRepo.GetByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, errutil.ErrNotFound) {
			return nil, errutil.NewInvalidArgumentError(ctx, "not a provider; call BecomeProvider first", nil)
		}
		return nil, err
	}
	if profile.Status == models.ProviderStatusBlocked {
		return nil, errutil.NewPermissionDeniedError(ctx, "this account is blocked from applying to become a provider", map[string]string{"requirement": "blocked"})
	}
	if ok, missing := providerProfileComplete(profile); !ok {
		return nil, errutil.NewInvalidArgumentError(ctx, "complete your provider profile before submitting", map[string]string{"requirement": missing})
	}
	// Identity gate (trust requirement → fail CLOSED).
	if s.verificationResolver == nil {
		return nil, errutil.NewInternalError(ctx, "identity verification is not configured")
	}
	summary, err := s.verificationResolver.GetUserVerificationSummary(ctx, userID)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, "could not confirm identity verification; please try again")
	}
	if summary == nil || !summary.SelfieVerified {
		return nil, errutil.NewInvalidArgumentError(ctx, "complete the selfie verification before submitting", map[string]string{"requirement": "selfie"})
	}
	if !summary.GovernmentIDVerified {
		return nil, errutil.NewInvalidArgumentError(ctx, "complete the Aadhaar verification before submitting", map[string]string{"requirement": "aadhaar"})
	}
	return s.providerProfileRepo.SubmitForReview(ctx, userID)
}

// GetProviderProfile returns a provider profile for any user (storefront read).
func (s *UserService) GetProviderProfile(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error) {
	if s.providerProfileRepo == nil {
		return nil, errutil.ErrNotFound
	}
	return s.providerProfileRepo.GetByUserID(ctx, userID)
}

// GetProviderProfiles batch-loads provider profiles for the given user IDs.
// Returns an empty map when provider storage is not configured (best-effort
// enrichment that must never break core user reads).
func (s *UserService) GetProviderProfiles(ctx context.Context, userIDs []uuid.UUID) map[uuid.UUID]*models.ProviderProfile {
	if s.providerProfileRepo == nil || len(userIDs) == 0 {
		return map[uuid.UUID]*models.ProviderProfile{}
	}
	profiles, err := s.providerProfileRepo.GetByUserIDs(ctx, userIDs)
	if err != nil {
		return map[uuid.UUID]*models.ProviderProfile{}
	}
	return profiles
}

// Staff moderation actions (admin-service only).
const (
	StaffProviderActionApprove   = "approve"
	StaffProviderActionReject    = "reject"
	StaffProviderActionBlock     = "block"
	StaffProviderActionUnblock   = "unblock"
	StaffProviderActionSuspend   = "suspend"
	StaffProviderActionReinstate = "reinstate"
)

// StaffListProviders lists provider profiles for the moderation console with an
// optional case-insensitive query (display_name/headline), an optional status
// filter (DB status string), and pagination. Returns rows joined with the
// owning user's display fields plus the total count.
func (s *UserService) StaffListProviders(ctx context.Context, query, statusFilter string, limit, offset int) ([]repository.StaffProviderRow, int64, error) {
	if s.providerProfileRepo == nil {
		return nil, 0, errutil.NewInternalError(ctx, "provider account storage is not configured")
	}
	return s.providerProfileRepo.ListForStaff(ctx, strings.TrimSpace(query), strings.TrimSpace(statusFilter), limit, offset)
}

// StaffGetProvider returns one provider profile (joined with the owning user's
// display fields) for the moderation console.
func (s *UserService) StaffGetProvider(ctx context.Context, userID uuid.UUID) (*repository.StaffProviderRow, error) {
	if s.providerProfileRepo == nil {
		return nil, errutil.NewInternalError(ctx, "provider account storage is not configured")
	}
	return s.providerProfileRepo.GetForStaff(ctx, userID)
}

// StaffModerateProvider applies a moderation action to a provider profile:
//   - approve / reinstate → LIVE (approve clears a PENDING review; reinstate un-suspends)
//   - suspend             → SUSPENDED
//   - reject              → REJECTED (user may edit & resubmit; rejection_count++)
//   - block               → BLOCKED (barred from re-applying)
//   - unblock             → REJECTED (lets a blocked user resubmit again)
//
// The reason + timestamp are persisted on the profile for the moderation audit
// trail; admin-service also records the actor in its own audit log. The updated
// row is returned.
func (s *UserService) StaffModerateProvider(ctx context.Context, userID uuid.UUID, action, reason string) (*repository.StaffProviderRow, error) {
	if s.providerProfileRepo == nil {
		return nil, errutil.NewInternalError(ctx, "provider account storage is not configured")
	}
	normalized := strings.ToLower(strings.TrimSpace(action))
	switch normalized {
	case StaffProviderActionReject:
		if _, err := s.providerProfileRepo.RejectApplication(ctx, userID, reason); err != nil {
			return nil, err
		}
	default:
		var newStatus string
		switch normalized {
		case StaffProviderActionApprove, StaffProviderActionReinstate:
			newStatus = models.ProviderStatusLive
		case StaffProviderActionSuspend:
			newStatus = models.ProviderStatusSuspended
		case StaffProviderActionBlock:
			newStatus = models.ProviderStatusBlocked
		case StaffProviderActionUnblock:
			// Unblock lets the user try again — drop them back to REJECTED so the
			// app shows the "edit & resubmit" affordance.
			newStatus = models.ProviderStatusRejected
		default:
			return nil, errutil.NewInvalidArgumentError(ctx, "action must be approve, reject, block, unblock, suspend, or reinstate", map[string]string{"action": "invalid"})
		}
		if _, err := s.providerProfileRepo.UpdateStatus(ctx, userID, newStatus, reason); err != nil {
			return nil, err
		}
	}
	// Best-effort: notify the applicant of an approve/reject decision (push +
	// in-app via notification-service). Never fails the moderation.
	s.notifyProviderDecision(ctx, normalized, userID, reason)
	return s.providerProfileRepo.GetForStaff(ctx, userID)
}

// notifyProviderDecision publishes an approve/reject decision so the
// notification service can push the applicant a localized message. Other
// actions (block/unblock/suspend/reinstate) don't notify. Best-effort.
func (s *UserService) notifyProviderDecision(ctx context.Context, action string, userID uuid.UUID, reason string) {
	if s.natsPublisher == nil {
		return
	}
	var eventType string
	switch action {
	case StaffProviderActionApprove:
		eventType = ProviderDecisionEventApproved
	case StaffProviderActionReject:
		eventType = ProviderDecisionEventRejected
	default:
		return
	}
	if err := s.natsPublisher.PublishProviderApplicationDecision(ctx, eventType, userID.String(), reason); err != nil {
		log.Printf("provider decision notification publish failed for %s: %v (best-effort)", userID, err)
	}
}

// StaffSetAcceptingBookings flips a provider's real-time availability toggle from
// the admin console (target provider, not the caller).
func (s *UserService) StaffSetAcceptingBookings(ctx context.Context, userID uuid.UUID, accepting bool) (*repository.StaffProviderRow, error) {
	if s.providerProfileRepo == nil {
		return nil, errutil.NewInternalError(ctx, "provider account storage is not configured")
	}
	if _, err := s.providerProfileRepo.SetAcceptingBookings(ctx, userID, accepting); err != nil {
		return nil, err
	}
	return s.providerProfileRepo.GetForStaff(ctx, userID)
}

// UpsertServicePackage creates or updates a service package owned by the caller.
func (s *UserService) UpsertServicePackage(ctx context.Context, providerID uuid.UUID, pkg *models.ServicePackage) (*models.ServicePackage, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	pkg.ProviderID = providerID
	if pkg.ID == uuid.Nil {
		pkg.ID = uuid.New()
	}
	pkg.CategoryID = strings.TrimSpace(pkg.CategoryID)
	pkg.SubcategoryID = strings.TrimSpace(pkg.SubcategoryID)
	pkg.Title = strings.TrimSpace(pkg.Title)
	pkg.Currency = strings.TrimSpace(pkg.Currency)

	// When the package is linked to an admin-curated catalog item, default its
	// title/duration from the item and enforce the item's price caps. If
	// booking-service is unreachable the caps are advisory (we proceed) so
	// package management never hard-depends on booking availability.
	if pkg.CatalogItemID != nil && *pkg.CatalogItemID != "" && s.catalogResolver != nil {
		item, err := s.catalogResolver.GetCatalogItem(ctx, *pkg.CatalogItemID)
		switch {
		case err != nil:
			log.Printf("catalog caps lookup failed for item %s: %v (proceeding, caps advisory)", *pkg.CatalogItemID, err)
		case item == nil || !item.Active:
			return nil, errutil.NewInvalidArgumentError(ctx, "catalog item not found or inactive", map[string]string{"catalog_item_id": "unknown or inactive"})
		default:
			if item.MinPriceMinor > 0 && pkg.PriceMinor < item.MinPriceMinor {
				return nil, errutil.NewInvalidArgumentError(ctx, "price is below the catalog item minimum", map[string]string{"price_minor": "below catalog minimum"})
			}
			if item.MaxPriceMinor > 0 && pkg.PriceMinor > item.MaxPriceMinor {
				return nil, errutil.NewInvalidArgumentError(ctx, "price exceeds the catalog item maximum", map[string]string{"price_minor": "above catalog maximum"})
			}
			if pkg.DurationMinutes <= 0 && item.DefaultDurationMinutes > 0 {
				pkg.DurationMinutes = item.DefaultDurationMinutes
			}
			if pkg.Title == "" {
				pkg.Title = item.Name
			}
		}
	}

	if pkg.Title == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "title is required", map[string]string{"title": "required"})
	}
	if pkg.SubcategoryID == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "subcategory_id is required", map[string]string{"subcategory_id": "required"})
	}
	if pkg.PriceMinor < 0 {
		return nil, errutil.NewInvalidArgumentError(ctx, "price_minor must be non-negative", map[string]string{"price_minor": "must be >= 0"})
	}
	if pkg.DurationMinutes <= 0 {
		return nil, errutil.NewInvalidArgumentError(ctx, "duration_minutes must be positive", map[string]string{"duration_minutes": "must be > 0"})
	}
	return s.servicePackageRepo.Upsert(ctx, pkg)
}

// SetAcceptingBookings flips the caller's real-time booking-availability toggle.
func (s *UserService) SetAcceptingBookings(ctx context.Context, userID uuid.UUID, accepting bool) (*models.ProviderProfile, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	return s.providerProfileRepo.SetAcceptingBookings(ctx, userID, accepting)
}

// ServiceabilityResult is the outcome of a CheckServiceability lookup.
type ServiceabilityResult struct {
	Serviced bool
	City     string // matched area's city, else the nearest area's city
	AreaID   string // matched ServedArea id when serviced; empty otherwise
	// ProviderOutside is set when the city is serviced but the address falls
	// outside the SPECIFIC provider's own service-area radius (per-provider gate).
	ProviderOutside bool
}

// ListServedAreas returns the active serviceability coverage areas.
func (s *UserService) ListServedAreas(ctx context.Context) ([]*models.ServedArea, error) {
	if s.servedAreaRepo == nil {
		return nil, errutil.NewInternalError(ctx, "serviceability storage is not configured")
	}
	return s.servedAreaRepo.ListActive(ctx)
}

// StaffListServedAreas returns ALL served areas (active + inactive) for the
// admin CMS.
func (s *UserService) StaffListServedAreas(ctx context.Context) ([]*models.ServedArea, error) {
	if s.servedAreaRepo == nil {
		return nil, errutil.NewInternalError(ctx, "serviceability storage is not configured")
	}
	return s.servedAreaRepo.ListAll(ctx)
}

// StaffUpsertServedArea creates or updates a served area (admin CMS).
func (s *UserService) StaffUpsertServedArea(ctx context.Context, area *models.ServedArea) (*models.ServedArea, error) {
	if s.servedAreaRepo == nil {
		return nil, errutil.NewInternalError(ctx, "serviceability storage is not configured")
	}
	if area == nil || strings.TrimSpace(area.City) == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "city is required", map[string]string{"city": "required"})
	}
	return s.servedAreaRepo.Upsert(ctx, area)
}

// StaffDeactivateServedArea flips a served area inactive (admin CMS).
func (s *UserService) StaffDeactivateServedArea(ctx context.Context, id uuid.UUID) (*models.ServedArea, error) {
	if s.servedAreaRepo == nil {
		return nil, errutil.NewInternalError(ctx, "serviceability storage is not configured")
	}
	return s.servedAreaRepo.Deactivate(ctx, id)
}

// CheckServiceability reports whether (lat,lng) falls inside an active served
// area, using an in-Go haversine (no PostGIS). When serviced, City/AreaID name
// the matched area; otherwise City is the nearest area's city (best-effort) so
// the client can show a friendly "not in <city> yet" message.
func (s *UserService) CheckServiceability(ctx context.Context, lat, lng float64) (*ServiceabilityResult, error) {
	if s.servedAreaRepo == nil {
		return nil, errutil.NewInternalError(ctx, "serviceability storage is not configured")
	}
	areas, err := s.servedAreaRepo.ListActive(ctx)
	if err != nil {
		return nil, err
	}
	nearestCity := ""
	nearestDist := math.MaxFloat64
	for _, a := range areas {
		d := haversineKm(lat, lng, a.CenterLat, a.CenterLng)
		if d <= float64(a.RadiusKm) {
			return &ServiceabilityResult{Serviced: true, City: a.City, AreaID: a.ID.String()}, nil
		}
		if d < nearestDist {
			nearestDist = d
			nearestCity = a.City
		}
	}
	return &ServiceabilityResult{Serviced: false, City: nearestCity}, nil
}

// CheckBookingAddress resolves a client's saved address and reports whether it
// falls in a served area, so booking-service can snapshot the address AND enforce
// serviceability server-side on CreateBooking. Addresses without coords cannot be
// verified and are allowed (fail-open, matching the client-side gate).
func (s *UserService) CheckBookingAddress(ctx context.Context, userID, addressID, providerID uuid.UUID) (*models.ClientAddress, *ServiceabilityResult, error) {
	if s.clientAddressRepo == nil {
		return nil, nil, errutil.NewInternalError(ctx, "address storage is not configured")
	}
	addr, err := s.clientAddressRepo.GetByIDForUser(ctx, userID, addressID)
	if err != nil {
		return nil, nil, err
	}
	if addr == nil {
		return nil, nil, errutil.ErrNotFound
	}
	if addr.Lat == nil || addr.Lng == nil || (*addr.Lat == 0 && *addr.Lng == 0) {
		return addr, &ServiceabilityResult{Serviced: true}, nil
	}
	result, err := s.CheckServiceability(ctx, *addr.Lat, *addr.Lng)
	if err != nil {
		return nil, nil, err
	}
	// When a provider is specified and the city-level check passed, ALSO enforce
	// that provider's coverage — mirroring discovery so the booking gate is never
	// weaker: a usable radius is the hard circle gate; otherwise fall back to the
	// provider's declared city (same as ListProvidersForService).
	if result.Serviced && providerID != uuid.Nil {
		if profile, pErr := s.GetProviderProfile(ctx, providerID); pErr == nil && profile != nil {
			cLat, cLng, hasCenter := usableServiceCenter(profile)
			radiusKm, hasRadius := usableServiceRadiusKm(profile)
			outside := false
			if hasCenter && hasRadius {
				outside = haversineKm(*addr.Lat, *addr.Lng, cLat, cLng) > float64(radiusKm)
			} else {
				outside = !providerCoversCity(profile, result.City)
			}
			if outside {
				return addr, &ServiceabilityResult{Serviced: false, City: result.City, ProviderOutside: true}, nil
			}
		}
	}
	return addr, result, nil
}

// usableServiceCenter returns the provider's service-area center, and true only
// when it is a REAL coordinate — non-nil and not the (0,0) sentinel. applyService
// Area persists a (0,0) center for city-only authoring (no map pin); (0,0) sits
// off the coast of Africa and must never be treated as a real service location,
// or the haversine gate would hide/block the provider everywhere.
func usableServiceCenter(p *models.ProviderProfile) (lat, lng float64, ok bool) {
	if p.ServiceAreaCenterLat == nil || p.ServiceAreaCenterLng == nil {
		return 0, 0, false
	}
	lat, lng = *p.ServiceAreaCenterLat, *p.ServiceAreaCenterLng
	if lat == 0 && lng == 0 {
		return 0, 0, false
	}
	return lat, lng, true
}

// usableServiceRadiusKm returns the provider's declared radius and true only when
// it is positive (a usable coverage gate); nil/0 means "no radius set".
func usableServiceRadiusKm(p *models.ProviderProfile) (int32, bool) {
	if p.ServiceAreaRadiusKm == nil || *p.ServiceAreaRadiusKm <= 0 {
		return 0, false
	}
	return *p.ServiceAreaRadiusKm, true
}

// providerCoversCity is the city-level fallback for providers that lack a
// usable service-area radius. We never hard-hide a provider we can't place: an
// unknown user city, or a provider with no service-area city, is included.
func providerCoversCity(p *models.ProviderProfile, userCity string) bool {
	if userCity == "" {
		return true
	}
	if p.ServiceAreaCity == nil || strings.TrimSpace(*p.ServiceAreaCity) == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(*p.ServiceAreaCity), userCity)
}

// haversineKm returns the great-circle distance between two lat/lng points (km).
func haversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const earthRadiusKm = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLng := (lng2 - lng1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
			math.Sin(dLng/2)*math.Sin(dLng/2)
	return earthRadiusKm * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// ListMyServicePackages returns the caller's service packages.
func (s *UserService) ListMyServicePackages(ctx context.Context, providerID uuid.UUID) ([]*models.ServicePackage, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	return s.servicePackageRepo.ListByProvider(ctx, providerID)
}

// ListProviderServicePackages returns a provider's service packages for read-only
// storefront views. Returns nil (no error) when provider storage is not
// configured, so it never breaks profile-preview reads.
func (s *UserService) ListProviderServicePackages(ctx context.Context, providerID uuid.UUID) []*models.ServicePackage {
	if s.servicePackageRepo == nil {
		return nil
	}
	packages, err := s.servicePackageRepo.ListByProvider(ctx, providerID)
	if err != nil {
		return nil
	}
	return packages
}

// ListProvidersForService returns LIVE providers who offer an active package
// for the subcategory, with in-Go haversine distance + radius filtering and
// pagination (no PostGIS). Providers paused via accepting_bookings stay
// visible (soft pause: unbookable, not hidden) but sink below accepting ones.
// booking-service consumes this.
func (s *UserService) ListProvidersForService(ctx context.Context, subcategoryID string, lat, lng float64, radiusKm, limit, offset int) ([]*ProviderServiceOffer, int64, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, 0, err
	}
	subcategoryID = strings.TrimSpace(subcategoryID)
	if subcategoryID == "" {
		return nil, 0, errutil.ErrInvalidArgument
	}
	rows, err := s.servicePackageRepo.ListProvidersForSubcategory(ctx, subcategoryID, providerOfferQueryCap)
	if err != nil {
		return nil, 0, err
	}
	hasGeo := lat != 0 || lng != 0
	// Coverage is keyed off each PROVIDER's own declared radius (not the caller's
	// requested radiusKm, which is kept only for back-compat). Resolve the user's
	// served city once so providers WITHOUT a usable radius can fall back to
	// city-level membership instead of being silently hidden.
	userCity := ""
	if hasGeo {
		if sv, sErr := s.CheckServiceability(ctx, lat, lng); sErr == nil && sv != nil {
			userCity = strings.TrimSpace(sv.City)
		}
	}
	type cand struct {
		profile *models.ProviderProfile
		pkg     *models.ServicePackage
		dist    float64
	}
	cands := make([]cand, 0, len(rows))
	for _, r := range rows {
		p := r.Profile
		dist := 0.0
		if hasGeo {
			cLat, cLng, hasCenter := usableServiceCenter(p)
			radiusKm, hasRadius := usableServiceRadiusKm(p)
			if hasCenter {
				dist = haversineKm(lat, lng, cLat, cLng)
			}
			if hasCenter && hasRadius {
				// Provider has a real center + usable radius → include iff inside it.
				if dist > float64(radiusKm) {
					continue
				}
			} else if !providerCoversCity(p, userCity) {
				// No usable radius (or no real pin) → city fallback (never hide what
				// we can't place). dist stays 0 → "distance unknown", not 8,000 km.
				continue
			}
		}
		cands = append(cands, cand{profile: p, pkg: r.Package, dist: dist})
	}
	if hasGeo {
		// Accepting pros first (soft pause sinks, never hides), then nearest.
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].profile.AcceptingBookings != cands[j].profile.AcceptingBookings {
				return cands[i].profile.AcceptingBookings
			}
			return cands[i].dist < cands[j].dist
		})
	}
	total := int64(len(cands))
	if offset < 0 {
		offset = 0
	}
	if offset > len(cands) {
		offset = len(cands)
	}
	end := len(cands)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	paged := cands[offset:end]
	userIDs := make([]uuid.UUID, 0, len(paged))
	for _, c := range paged {
		userIDs = append(userIDs, c.profile.UserID)
	}
	users, err := s.userRepo.GetByIDs(ctx, userIDs) // batch — avoids per-candidate N+1
	if err != nil {
		return nil, 0, err
	}
	offers := make([]*ProviderServiceOffer, 0, len(paged))
	for _, c := range paged { // preserve the (distance/insertion) order of paged
		u, ok := users[c.profile.UserID]
		if !ok {
			continue
		}
		offers = append(offers, &ProviderServiceOffer{User: u, Package: c.pkg, DistanceKm: c.dist})
	}
	return offers, total, nil
}

// NearbyProviderResult is a LIVE provider near the query point, with their
// distinct active service titles + subcategory ids. Built by
// [UserService.ListNearbyProviders] for the "Top pros near you" home rail.
type NearbyProviderResult struct {
	User           *models.User
	DistanceKm     float64
	ServiceNames   []string
	SubcategoryIDs []string
}

const (
	nearbyProvidersDefaultLimit = 12
	nearbyProvidersMaxLimit     = 50
	topServicesCap              = 4 // distinct names/ids surfaced per pro
)

// ListNearbyProviders returns LIVE providers near a point, regardless of
// subcategory, ranked accepting-first then by distance (when geo supplied).
// Paused (non-accepting) pros stay visible per the soft-pause semantics.
// Mirrors the radius/city coverage rules of ListProvidersForService.
func (s *UserService) ListNearbyProviders(ctx context.Context, lat, lng float64, radiusKm, limit int) ([]*NearbyProviderResult, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > nearbyProvidersMaxLimit {
		limit = nearbyProvidersDefaultLimit
	}
	rows, err := s.servicePackageRepo.ListLiveProvidersWithServices(ctx, providerOfferQueryCap)
	if err != nil {
		return nil, err
	}
	hasGeo := lat != 0 || lng != 0
	userCity := ""
	if hasGeo {
		if sv, sErr := s.CheckServiceability(ctx, lat, lng); sErr == nil && sv != nil {
			userCity = strings.TrimSpace(sv.City)
		}
	}
	type cand struct {
		row  repository.NearbyProviderRow
		dist float64
	}
	cands := make([]cand, 0, len(rows))
	for _, r := range rows {
		p := r.Profile
		dist := 0.0
		if hasGeo {
			cLat, cLng, hasCenter := usableServiceCenter(p)
			rad, hasRadius := usableServiceRadiusKm(p)
			if hasCenter {
				dist = haversineKm(lat, lng, cLat, cLng)
			}
			if hasCenter && hasRadius {
				if dist > float64(rad) {
					continue
				}
			} else if !providerCoversCity(p, userCity) {
				continue
			}
		}
		cands = append(cands, cand{row: r, dist: dist})
	}
	if hasGeo {
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].row.Profile.AcceptingBookings != cands[j].row.Profile.AcceptingBookings {
				return cands[i].row.Profile.AcceptingBookings
			}
			return cands[i].dist < cands[j].dist
		})
	}
	if len(cands) > limit {
		cands = cands[:limit]
	}
	ids := make([]uuid.UUID, 0, len(cands))
	for _, c := range cands {
		ids = append(ids, c.row.Profile.UserID)
	}
	users, err := s.userRepo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*NearbyProviderResult, 0, len(cands))
	for _, c := range cands {
		u, ok := users[c.row.Profile.UserID]
		if !ok {
			continue
		}
		out = append(out, &NearbyProviderResult{
			User:           u,
			DistanceKm:     c.dist,
			ServiceNames:   capStrings(c.row.ServiceTitles, topServicesCap),
			SubcategoryIDs: capStrings(c.row.SubcategoryIDs, topServicesCap),
		})
	}
	return out, nil
}

// capStrings returns at most n non-empty trimmed strings, order-preserving.
func capStrings(in []string, n int) []string {
	out := make([]string, 0, n)
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		out = append(out, s)
		if len(out) >= n {
			break
		}
	}
	return out
}

// GetProviderStorefront returns a provider's public user + active service
// packages for the storefront (booking-service adds ratings/reviews).
func (s *UserService) GetProviderStorefront(ctx context.Context, providerID uuid.UUID) (*models.User, []*models.ServicePackage, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, nil, err
	}
	user, err := s.userRepo.GetByID(ctx, providerID)
	if err != nil {
		return nil, nil, err
	}
	packages, err := s.servicePackageRepo.ListByProvider(ctx, providerID)
	if err != nil {
		return nil, nil, err
	}
	active := make([]*models.ServicePackage, 0, len(packages))
	for _, p := range packages {
		if p.Active {
			active = append(active, p)
		}
	}
	return user, active, nil
}

// DeleteServicePackage removes a service package owned by the caller.
func (s *UserService) DeleteServicePackage(ctx context.Context, providerID, packageID uuid.UUID) error {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return err
	}
	return s.servicePackageRepo.Delete(ctx, providerID, packageID)
}

// SaveProvider bookmarks a provider for the caller.
func (s *UserService) SaveProvider(ctx context.Context, userID, providerID uuid.UUID) error {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return err
	}
	if userID == providerID {
		return errutil.NewInvalidArgumentError(ctx, "cannot save yourself", nil)
	}
	// Validate the provider exists.
	if _, err := s.userRepo.GetByID(ctx, providerID); err != nil {
		return err
	}
	return s.savedProviderRepo.Save(ctx, userID, providerID)
}

// UnsaveProvider removes a provider bookmark for the caller.
func (s *UserService) UnsaveProvider(ctx context.Context, userID, providerID uuid.UUID) error {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return err
	}
	return s.savedProviderRepo.Unsave(ctx, userID, providerID)
}

// ListSavedProviders returns the caller's saved providers (as full users) and the total count.
func (s *UserService) ListSavedProviders(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, int64, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, 0, err
	}
	if limit <= 0 {
		limit = s.config.Service.DefaultPageSize
	}
	if limit > s.config.Service.MaxPageSize {
		limit = s.config.Service.MaxPageSize
	}
	saved, err := s.savedProviderRepo.List(ctx, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.savedProviderRepo.Count(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	users := make([]*models.User, 0, len(saved))
	for _, sp := range saved {
		user, err := s.userRepo.GetByID(ctx, sp.ProviderID)
		if err != nil {
			// Skip providers that have since been deleted.
			if errors.Is(err, errutil.ErrNotFound) {
				continue
			}
			return nil, 0, err
		}
		users = append(users, user)
	}
	return users, total, nil
}

// UpsertAddress creates or updates an address owned by the caller.
func (s *UserService) UpsertAddress(ctx context.Context, userID uuid.UUID, address *models.ClientAddress) (*models.ClientAddress, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	address.UserID = userID
	if address.ID == uuid.Nil {
		address.ID = uuid.New()
	}
	address.Label = strings.TrimSpace(address.Label)
	address.Line1 = strings.TrimSpace(address.Line1)
	address.Area = strings.TrimSpace(address.Area)
	address.City = strings.TrimSpace(address.City)
	if address.Line1 == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "line1 is required", map[string]string{"line1": "required"})
	}
	return s.clientAddressRepo.Upsert(ctx, address)
}

// ListAddresses returns the caller's addresses.
func (s *UserService) ListAddresses(ctx context.Context, userID uuid.UUID) ([]*models.ClientAddress, error) {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return nil, err
	}
	return s.clientAddressRepo.ListByUser(ctx, userID)
}

// DeleteAddress removes an address owned by the caller.
func (s *UserService) DeleteAddress(ctx context.Context, userID, addressID uuid.UUID) error {
	if err := s.requireProviderAccountDeps(ctx); err != nil {
		return err
	}
	return s.clientAddressRepo.Delete(ctx, userID, addressID)
}

// purgeProviderAccountData removes all provider + client-account rows for a user
// during account deletion. Best-effort: returns the first error encountered.
func (s *UserService) purgeProviderAccountData(ctx context.Context, userID uuid.UUID) error {
	if s.servicePackageRepo != nil {
		if err := s.servicePackageRepo.DeleteByProvider(ctx, userID); err != nil {
			return err
		}
	}
	if s.savedProviderRepo != nil {
		if err := s.savedProviderRepo.DeleteAllForUser(ctx, userID); err != nil {
			return err
		}
	}
	if s.clientAddressRepo != nil {
		if err := s.clientAddressRepo.DeleteByUser(ctx, userID); err != nil {
			return err
		}
	}
	if s.providerProfileRepo != nil {
		if err := s.providerProfileRepo.DeleteByUserID(ctx, userID); err != nil {
			return err
		}
	}
	return nil
}
