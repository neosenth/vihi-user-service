package service

import (
	"context"
	"errors"
	"strings"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
)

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

// deriveProviderStatus picks LIVE once the profile has at least one category and
// a service area; otherwise ONBOARDING. SUSPENDED is preserved (only an admin
// path would clear it).
func deriveProviderStatus(current string, profile *models.ProviderProfile) string {
	if current == models.ProviderStatusSuspended {
		return models.ProviderStatusSuspended
	}
	if len(profile.CategoryIDs) > 0 && profile.HasServiceArea() {
		return models.ProviderStatusLive
	}
	return models.ProviderStatusOnboarding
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

// BecomeProvider initializes the caller's provider profile. If a profile already
// exists it is returned unchanged (idempotent). New profiles start ONBOARDING,
// or LIVE if the optional category_ids + service_area already satisfy the bar.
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
	pkg.Title = strings.TrimSpace(pkg.Title)
	pkg.Currency = strings.TrimSpace(pkg.Currency)
	if pkg.Title == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "title is required", map[string]string{"title": "required"})
	}
	if pkg.PriceMinor < 0 {
		return nil, errutil.NewInvalidArgumentError(ctx, "price_minor must be non-negative", map[string]string{"price_minor": "must be >= 0"})
	}
	return s.servicePackageRepo.Upsert(ctx, pkg)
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
