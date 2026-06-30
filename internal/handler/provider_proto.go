package handler

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
	"vihi-user-service/internal/service"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
)

// buildProviderProfileInput converts proto request fields into the service input.
func buildProviderProfileInput(categoryIDs []string, area *userv1.ServiceArea, headline, bioLong string) service.ProviderProfileInput {
	input := service.ProviderProfileInput{
		CategoryIDs: append([]string(nil), categoryIDs...),
		Headline:    headline,
		BioLong:     bioLong,
	}
	if area != nil {
		input.ServiceArea = &service.ServiceAreaInput{
			City:      area.GetCity(),
			CenterLat: area.GetCenterLat(),
			CenterLng: area.GetCenterLng(),
			RadiusKm:  area.GetRadiusKm(),
		}
	}
	return input
}

// providerStatusToProto maps the DB status string to the proto enum.
func providerStatusToProto(status string) userv1.ProviderStatus {
	switch status {
	case models.ProviderStatusNone:
		return userv1.ProviderStatus_PROVIDER_STATUS_NONE
	case models.ProviderStatusOnboarding:
		return userv1.ProviderStatus_PROVIDER_STATUS_ONBOARDING
	case models.ProviderStatusPendingReview:
		return userv1.ProviderStatus_PROVIDER_STATUS_PENDING_REVIEW
	case models.ProviderStatusLive:
		return userv1.ProviderStatus_PROVIDER_STATUS_LIVE
	case models.ProviderStatusSuspended:
		return userv1.ProviderStatus_PROVIDER_STATUS_SUSPENDED
	case models.ProviderStatusRejected:
		return userv1.ProviderStatus_PROVIDER_STATUS_REJECTED
	case models.ProviderStatusBlocked:
		return userv1.ProviderStatus_PROVIDER_STATUS_BLOCKED
	default:
		return userv1.ProviderStatus_PROVIDER_STATUS_UNSPECIFIED
	}
}

// staffProviderStatusString maps the internal DB status to the staff-console
// status string. The vocabulary matches the lifecycle states 1:1 so the console
// can distinguish none/onboarding/pending/live/suspended (the approval gate
// surfaces "pending" as a real review state, not a catch-all).
func staffProviderStatusString(status string) string {
	switch status {
	case models.ProviderStatusLive:
		return "live"
	case models.ProviderStatusSuspended:
		return "suspended"
	case models.ProviderStatusPendingReview:
		return "pending"
	case models.ProviderStatusOnboarding:
		return "onboarding"
	case models.ProviderStatusRejected:
		return "rejected"
	case models.ProviderStatusBlocked:
		return "blocked"
	case models.ProviderStatusNone:
		return "none"
	default:
		return "pending"
	}
}

// staffPayoutAccountStatusString derives a coarse payout-account status from the
// provider's payout_ready flag. The authoritative payout-account status lives in
// payment-service; this is a best-effort hint for the console (no cross-call).
func staffPayoutAccountStatusString(payoutReady bool) string {
	if payoutReady {
		return "active"
	}
	return "none"
}

// toProtoStaffProviderSummary builds the staff-console provider summary from a
// repository StaffProviderRow. avg_rating and completed_bookings_count are owned
// by booking-service; we set avg_rating to 0 (no cross-call here) and surface the
// completed-bookings counter mirrored onto the provider profile.
func toProtoStaffProviderSummary(row *repository.StaffProviderRow) *userv1.StaffProviderSummary {
	if row == nil || row.Profile == nil {
		return nil
	}
	p := row.Profile
	return &userv1.StaffProviderSummary{
		UserId:              p.UserID.String(),
		DisplayName:         row.DisplayName,
		AvatarUrl:           row.AvatarURL,
		Headline:            p.Headline,
		CategoryIds:         append([]string(nil), p.CategoryIDs...),
		ProviderStatus:      staffProviderStatusString(p.Status),
		PayoutAccountStatus: staffPayoutAccountStatusString(p.PayoutReady),
		// avg_rating lives in booking-service; do NOT cross-call here.
		AvgRating:              0,
		CompletedBookingsCount: p.CompletedBookingsCount,
		ServiceArea:            toProtoServiceArea(p),
		BioLong:                p.BioLong,
		AcceptingBookings:      p.AcceptingBookings,
		StatusReason:           ptrString(p.StatusReason),
		RejectionCount:         p.RejectionCount,
	}
}

// ptrString safely dereferences an optional string column.
func ptrString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// strPtrOrNil returns nil for an empty string, else a pointer to it — used to
// store optional foreign keys (e.g. catalog_item_id) as SQL NULL when unset.
func strPtrOrNil(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func toProtoServiceArea(p *models.ProviderProfile) *userv1.ServiceArea {
	if p == nil || !p.HasServiceArea() {
		return nil
	}
	area := &userv1.ServiceArea{}
	if p.ServiceAreaCity != nil {
		area.City = *p.ServiceAreaCity
	}
	if p.ServiceAreaCenterLat != nil {
		area.CenterLat = *p.ServiceAreaCenterLat
	}
	if p.ServiceAreaCenterLng != nil {
		area.CenterLng = *p.ServiceAreaCenterLng
	}
	if p.ServiceAreaRadiusKm != nil {
		area.RadiusKm = *p.ServiceAreaRadiusKm
	}
	return area
}

// toProtoProviderProfile converts an internal provider profile to its proto form.
func toProtoProviderProfile(p *models.ProviderProfile) *userv1.ProviderProfile {
	if p == nil {
		return nil
	}
	return &userv1.ProviderProfile{
		Status:                 providerStatusToProto(p.Status),
		CategoryIds:            append([]string(nil), p.CategoryIDs...),
		ServiceArea:            toProtoServiceArea(p),
		Headline:               p.Headline,
		BioLong:                p.BioLong,
		PayoutReady:            p.PayoutReady,
		CompletedBookingsCount: p.CompletedBookingsCount,
		AcceptingBookings:      p.AcceptingBookings,
		// Verified mirrors LIVE (approved/published) for now; tie to KYC later.
		Verified:       p.Status == models.ProviderStatusLive,
		StatusReason:   ptrString(p.StatusReason),
		RejectionCount: p.RejectionCount,
		CanResubmit:    p.Status == models.ProviderStatusRejected,
	}
}

// toProtoServicePackage converts an internal service package to its proto form.
func toProtoServicePackage(p *models.ServicePackage) *userv1.ServicePackage {
	if p == nil {
		return nil
	}
	return &userv1.ServicePackage{
		Id:              p.ID.String(),
		ProviderId:      p.ProviderID.String(),
		CategoryId:      p.CategoryID,
		SubcategoryId:   p.SubcategoryID,
		Title:           p.Title,
		Description:     p.Description,
		PriceMinor:      p.PriceMinor,
		Currency:        p.Currency,
		DurationMinutes: p.DurationMinutes,
		Perks:           append([]string(nil), p.Perks...),
		Active:          p.Active,
		CatalogItemId:   ptrString(p.CatalogItemID),
	}
}

// toProtoServedArea converts a served-area config row to its proto form.
func toProtoServedArea(a *models.ServedArea) *userv1.ServedArea {
	if a == nil {
		return nil
	}
	return &userv1.ServedArea{
		Id:          a.ID.String(),
		City:        a.City,
		CenterLat:   a.CenterLat,
		CenterLng:   a.CenterLng,
		RadiusKm:    a.RadiusKm,
		Active:      a.Active,
		DisplayName: a.DisplayName,
		ImageUrl:    a.ImageURL,
		Tagline:     a.Tagline,
		SortOrder:   a.SortOrder,
	}
}

// servedAreaFromProto builds a model from the staff upsert proto. An empty/invalid
// id yields uuid.Nil so the repository assigns a fresh one (create).
func servedAreaFromProto(p *userv1.ServedArea) *models.ServedArea {
	if p == nil {
		return nil
	}
	id, _ := uuid.Parse(p.GetId())
	display := p.GetDisplayName()
	if display == "" {
		display = p.GetCity()
	}
	return &models.ServedArea{
		ID:          id,
		City:        p.GetCity(),
		CenterLat:   p.GetCenterLat(),
		CenterLng:   p.GetCenterLng(),
		RadiusKm:    p.GetRadiusKm(),
		Active:      p.GetActive(),
		DisplayName: display,
		ImageURL:    p.GetImageUrl(),
		Tagline:     p.GetTagline(),
		SortOrder:   p.GetSortOrder(),
	}
}

// toProtoClientAddress converts an internal client address to its proto form.
func toProtoClientAddress(a *models.ClientAddress) *userv1.ClientAddress {
	if a == nil {
		return nil
	}
	addr := &userv1.ClientAddress{
		Id:        a.ID.String(),
		Label:     a.Label,
		Line1:     a.Line1,
		Area:      a.Area,
		City:      a.City,
		IsDefault: a.IsDefault,
	}
	if a.Lat != nil {
		addr.Lat = *a.Lat
	}
	if a.Lng != nil {
		addr.Lng = *a.Lng
	}
	return addr
}

// toProtoProviderStorefrontPreview builds the shareable storefront preview for a
// provider. startingPriceMinor/currency are derived from the cheapest active
// package, when available.
func toProtoProviderStorefrontPreview(
	user *models.User,
	profile *models.ProviderProfile,
	packages []*models.ServicePackage,
) *userv1.ProviderStorefrontPreview {
	if user == nil || profile == nil {
		return nil
	}
	preview := &userv1.ProviderStorefrontPreview{
		UserId:      user.ID.String(),
		DisplayName: notificationActorDisplayName(user),
		AvatarUrl:   getStringValue(user.AvatarURL),
		Headline:    profile.Headline,
		CategoryIds: append([]string(nil), profile.CategoryIDs...),
	}
	for _, pkg := range packages {
		if pkg == nil || !pkg.Active {
			continue
		}
		if preview.Currency == "" || pkg.PriceMinor < preview.StartingPriceMinor {
			preview.StartingPriceMinor = pkg.PriceMinor
			preview.Currency = pkg.Currency
		}
	}
	return preview
}

// populateUserProviderProfile sets is_provider + provider_profile on a User proto
// (best-effort; never errors). Used for self/single-user reads.
func populateUserProviderProfile(ctx context.Context, svc *service.UserService, user *models.User, proto *userv1.User) {
	if user == nil || proto == nil {
		return
	}
	profile, err := svc.GetProviderProfile(ctx, user.ID)
	if err != nil || profile == nil {
		return
	}
	proto.IsProvider = true
	proto.ProviderProfile = toProtoProviderProfile(profile)
}

// populateInternalUserProviderProfile sets is_provider + provider_profile on an
// InternalUser proto (best-effort; never errors).
func populateInternalUserProviderProfile(ctx context.Context, svc *service.UserService, user *models.User, proto *userv1.InternalUser) {
	if user == nil || proto == nil {
		return
	}
	profile, err := svc.GetProviderProfile(ctx, user.ID)
	if err != nil || profile == nil {
		return
	}
	proto.IsProvider = true
	proto.ProviderProfile = toProtoProviderProfile(profile)
}

// populatePublicUserProviderProfile sets is_provider + provider_profile on a
// single PublicUser proto (best-effort; never errors).
func populatePublicUserProviderProfile(ctx context.Context, svc *service.UserService, user *models.User, proto *userv1.PublicUser) {
	if user == nil || proto == nil {
		return
	}
	profile, err := svc.GetProviderProfile(ctx, user.ID)
	if err != nil || profile == nil {
		return
	}
	proto.IsProvider = true
	proto.ProviderProfile = toProtoProviderProfile(profile)
}

// populatePublicUserProviderProfiles batch-populates is_provider +
// provider_profile across a slice of PublicUser protos (avoids N+1). users and
// protos must be index-aligned.
func populatePublicUserProviderProfiles(ctx context.Context, svc *service.UserService, users []*models.User, protos []*userv1.PublicUser) {
	if len(users) == 0 || len(protos) == 0 {
		return
	}
	ids := make([]uuid.UUID, 0, len(users))
	for _, u := range users {
		if u != nil {
			ids = append(ids, u.ID)
		}
	}
	profiles := svc.GetProviderProfiles(ctx, ids)
	if len(profiles) == 0 {
		return
	}
	for i, u := range users {
		if u == nil || i >= len(protos) || protos[i] == nil {
			continue
		}
		if profile, ok := profiles[u.ID]; ok && profile != nil {
			protos[i].IsProvider = true
			protos[i].ProviderProfile = toProtoProviderProfile(profile)
		}
	}
}

// populateInternalUserProviderProfiles batch-populates is_provider +
// provider_profile across a slice of InternalUser protos. users and protos must
// be index-aligned.
func populateInternalUserProviderProfiles(ctx context.Context, svc *service.UserService, users []*models.User, protos []*userv1.InternalUser) {
	if len(users) == 0 || len(protos) == 0 {
		return
	}
	ids := make([]uuid.UUID, 0, len(users))
	for _, u := range users {
		if u != nil {
			ids = append(ids, u.ID)
		}
	}
	profiles := svc.GetProviderProfiles(ctx, ids)
	if len(profiles) == 0 {
		return
	}
	for i, u := range users {
		if u == nil || i >= len(protos) || protos[i] == nil {
			continue
		}
		if profile, ok := profiles[u.ID]; ok && profile != nil {
			protos[i].IsProvider = true
			protos[i].ProviderProfile = toProtoProviderProfile(profile)
		}
	}
}
