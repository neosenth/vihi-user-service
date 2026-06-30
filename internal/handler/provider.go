package handler

import (
	"context"
	"math"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
)

// ============================================================================
// CELEBRATIONS PIVOT: PROVIDER + CLIENT-ACCOUNT RPCs
// ============================================================================

// Provider account

// BecomeProvider initializes the caller's provider profile.
func (h *UserHandler) BecomeProvider(ctx context.Context, req *connect.Request[userv1.BecomeProviderRequest]) (*connect.Response[userv1.BecomeProviderResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	input := buildProviderProfileInput(req.Msg.GetCategoryIds(), req.Msg.GetServiceArea(), req.Msg.GetHeadline(), "")
	profile, err := h.service.BecomeProvider(ctx, userID, input)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.BecomeProviderResponse{
		ProviderProfile: toProtoProviderProfile(profile),
	}), nil
}

// UpsertProviderProfile updates the caller's provider profile.
func (h *UserHandler) UpsertProviderProfile(ctx context.Context, req *connect.Request[userv1.UpsertProviderProfileRequest]) (*connect.Response[userv1.UpsertProviderProfileResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	in := req.Msg.GetProviderProfile()
	if in == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "provider_profile is required", map[string]string{"provider_profile": "required"})
	}

	input := buildProviderProfileInput(in.GetCategoryIds(), in.GetServiceArea(), in.GetHeadline(), in.GetBioLong())
	profile, err := h.service.UpsertProviderProfile(ctx, userID, input)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.UpsertProviderProfileResponse{
		ProviderProfile: toProtoProviderProfile(profile),
	}), nil
}

// SubmitProviderApplication promotes the caller's complete, identity-verified
// draft to PENDING_REVIEW (the explicit submit / resubmit). The service enforces
// the completeness + selfie + Aadhaar gate and returns a descriptive error
// (with a `requirement` detail) when a precondition is unmet.
func (h *UserHandler) SubmitProviderApplication(ctx context.Context, req *connect.Request[userv1.SubmitProviderApplicationRequest]) (*connect.Response[userv1.SubmitProviderApplicationResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	profile, err := h.service.SubmitProviderApplication(ctx, userID)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.SubmitProviderApplicationResponse{
		ProviderProfile: toProtoProviderProfile(profile),
	}), nil
}

// GetMyProviderProfile returns the caller's provider profile.
func (h *UserHandler) GetMyProviderProfile(ctx context.Context, req *connect.Request[userv1.GetMyProviderProfileRequest]) (*connect.Response[userv1.GetMyProviderProfileResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	profile, err := h.service.GetMyProviderProfile(ctx, userID)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.GetMyProviderProfileResponse{
		ProviderProfile: toProtoProviderProfile(profile),
	}), nil
}

// Service packages

// UpsertServicePackage creates or updates a service package owned by the caller.
func (h *UserHandler) UpsertServicePackage(ctx context.Context, req *connect.Request[userv1.UpsertServicePackageRequest]) (*connect.Response[userv1.UpsertServicePackageResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	in := req.Msg.GetServicePackage()
	if in == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "service_package is required", map[string]string{"service_package": "required"})
	}

	pkg := &models.ServicePackage{
		CategoryID:      in.GetCategoryId(),
		SubcategoryID:   in.GetSubcategoryId(),
		Title:           in.GetTitle(),
		Description:     in.GetDescription(),
		PriceMinor:      in.GetPriceMinor(),
		Currency:        in.GetCurrency(),
		DurationMinutes: in.GetDurationMinutes(),
		Perks:           in.GetPerks(),
		Active:          in.GetActive(),
		CatalogItemID:   strPtrOrNil(in.GetCatalogItemId()),
	}
	if id := in.GetId(); id != "" {
		parsed, parseErr := uuid.Parse(id)
		if parseErr != nil {
			return nil, errutil.NewInvalidArgumentError(ctx, "invalid package id format", map[string]string{"id": "must be a valid UUID"})
		}
		pkg.ID = parsed
	}

	saved, err := h.service.UpsertServicePackage(ctx, userID, pkg)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.UpsertServicePackageResponse{
		ServicePackage: toProtoServicePackage(saved),
	}), nil
}

// ListMyServicePackages returns the caller's service packages.
func (h *UserHandler) ListMyServicePackages(ctx context.Context, req *connect.Request[userv1.ListMyServicePackagesRequest]) (*connect.Response[userv1.ListMyServicePackagesResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	packages, err := h.service.ListMyServicePackages(ctx, userID)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	protoPackages := make([]*userv1.ServicePackage, 0, len(packages))
	for _, pkg := range packages {
		protoPackages = append(protoPackages, toProtoServicePackage(pkg))
	}

	return connect.NewResponse(&userv1.ListMyServicePackagesResponse{
		Packages: protoPackages,
	}), nil
}

// DeleteServicePackage removes a service package owned by the caller.
func (h *UserHandler) DeleteServicePackage(ctx context.Context, req *connect.Request[userv1.DeleteServicePackageRequest]) (*connect.Response[userv1.DeleteServicePackageResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetPackageId() == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "package_id is required", map[string]string{"package_id": "required"})
	}
	packageID, err := uuid.Parse(req.Msg.GetPackageId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid package id format", map[string]string{"package_id": "must be a valid UUID"})
	}

	if err := h.service.DeleteServicePackage(ctx, userID, packageID); err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.DeleteServicePackageResponse{}), nil
}

// Availability + serviceability

// SetProviderAvailability toggles the caller's real-time booking-availability
// flag (online/offline for bookings; distinct from chat presence).
func (h *UserHandler) SetProviderAvailability(ctx context.Context, req *connect.Request[userv1.SetProviderAvailabilityRequest]) (*connect.Response[userv1.SetProviderAvailabilityResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	profile, err := h.service.SetAcceptingBookings(ctx, userID, req.Msg.GetAcceptingBookings())
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.SetProviderAvailabilityResponse{
		ProviderProfile: toProtoProviderProfile(profile),
	}), nil
}

// CheckServiceability reports whether a lat/lng falls inside an active served
// area (in-Go haversine). Public: called on app open + address change.
func (h *UserHandler) CheckServiceability(ctx context.Context, req *connect.Request[userv1.CheckServiceabilityRequest]) (*connect.Response[userv1.CheckServiceabilityResponse], error) {
	result, err := h.service.CheckServiceability(ctx, req.Msg.GetLat(), req.Msg.GetLng())
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	resp := &userv1.CheckServiceabilityResponse{
		Serviced: result.Serviced,
		City:     result.City,
		AreaId:   result.AreaID,
	}
	if !result.Serviced {
		if result.City != "" {
			resp.Message = "We're not in " + result.City + " yet"
		} else {
			resp.Message = "We're not in your area yet"
		}
	}
	return connect.NewResponse(resp), nil
}

// ListServedAreas returns the active serviceability coverage areas. Public.
func (h *UserHandler) ListServedAreas(ctx context.Context, req *connect.Request[userv1.ListServedAreasRequest]) (*connect.Response[userv1.ListServedAreasResponse], error) {
	areas, err := h.service.ListServedAreas(ctx)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	protoAreas := make([]*userv1.ServedArea, 0, len(areas))
	for _, a := range areas {
		protoAreas = append(protoAreas, toProtoServedArea(a))
	}
	return connect.NewResponse(&userv1.ListServedAreasResponse{Areas: protoAreas}), nil
}

// Saved providers

// SaveProvider bookmarks a provider for the caller.
func (h *UserHandler) SaveProvider(ctx context.Context, req *connect.Request[userv1.SaveProviderRequest]) (*connect.Response[userv1.SaveProviderResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetProviderId() == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "provider_id is required", map[string]string{"provider_id": "required"})
	}
	providerID, err := uuid.Parse(req.Msg.GetProviderId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid provider id format", map[string]string{"provider_id": "must be a valid UUID"})
	}

	if err := h.service.SaveProvider(ctx, userID, providerID); err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.SaveProviderResponse{}), nil
}

// UnsaveProvider removes a provider bookmark for the caller.
func (h *UserHandler) UnsaveProvider(ctx context.Context, req *connect.Request[userv1.UnsaveProviderRequest]) (*connect.Response[userv1.UnsaveProviderResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetProviderId() == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "provider_id is required", map[string]string{"provider_id": "required"})
	}
	providerID, err := uuid.Parse(req.Msg.GetProviderId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid provider id format", map[string]string{"provider_id": "must be a valid UUID"})
	}

	if err := h.service.UnsaveProvider(ctx, userID, providerID); err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.UnsaveProviderResponse{}), nil
}

// ListSavedProviders returns the caller's saved providers as PublicUser entries.
func (h *UserHandler) ListSavedProviders(ctx context.Context, req *connect.Request[userv1.ListSavedProvidersRequest]) (*connect.Response[userv1.ListSavedProvidersResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}
	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}

	limit := int(pageSize)
	offset := int((page - 1) * pageSize)

	users, total, err := h.service.ListSavedProviders(ctx, userID, limit, offset)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	protoUsers := h.enrichPublicUsersWithFollowing(ctx, users)

	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))

	return connect.NewResponse(&userv1.ListSavedProvidersResponse{
		Providers: protoUsers,
		Pagination: &commonv1.PaginationResponse{
			Page:        page,
			PageSize:    pageSize,
			TotalPages:  totalPages,
			TotalItems:  total,
			HasNext:     page < totalPages,
			HasPrevious: page > 1,
		},
	}), nil
}

// Client addresses

// UpsertAddress creates or updates an address owned by the caller.
func (h *UserHandler) UpsertAddress(ctx context.Context, req *connect.Request[userv1.UpsertAddressRequest]) (*connect.Response[userv1.UpsertAddressResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	in := req.Msg.GetAddress()
	if in == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "address is required", map[string]string{"address": "required"})
	}

	address := &models.ClientAddress{
		Label:     in.GetLabel(),
		Line1:     in.GetLine1(),
		Area:      in.GetArea(),
		City:      in.GetCity(),
		IsDefault: in.GetIsDefault(),
	}
	if in.GetLat() != 0 || in.GetLng() != 0 {
		lat := in.GetLat()
		lng := in.GetLng()
		address.Lat = &lat
		address.Lng = &lng
	}
	if id := in.GetId(); id != "" {
		parsed, parseErr := uuid.Parse(id)
		if parseErr != nil {
			return nil, errutil.NewInvalidArgumentError(ctx, "invalid address id format", map[string]string{"id": "must be a valid UUID"})
		}
		address.ID = parsed
	}

	saved, err := h.service.UpsertAddress(ctx, userID, address)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.UpsertAddressResponse{
		Address: toProtoClientAddress(saved),
	}), nil
}

// ListAddresses returns the caller's addresses.
func (h *UserHandler) ListAddresses(ctx context.Context, req *connect.Request[userv1.ListAddressesRequest]) (*connect.Response[userv1.ListAddressesResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	addresses, err := h.service.ListAddresses(ctx, userID)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	protoAddresses := make([]*userv1.ClientAddress, 0, len(addresses))
	for _, address := range addresses {
		protoAddresses = append(protoAddresses, toProtoClientAddress(address))
	}

	return connect.NewResponse(&userv1.ListAddressesResponse{
		Addresses: protoAddresses,
	}), nil
}

// DeleteAddress removes an address owned by the caller.
func (h *UserHandler) DeleteAddress(ctx context.Context, req *connect.Request[userv1.DeleteAddressRequest]) (*connect.Response[userv1.DeleteAddressResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetAddressId() == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "address_id is required", map[string]string{"address_id": "required"})
	}
	addressID, err := uuid.Parse(req.Msg.GetAddressId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid address id format", map[string]string{"address_id": "must be a valid UUID"})
	}

	if err := h.service.DeleteAddress(ctx, userID, addressID); err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}

	return connect.NewResponse(&userv1.DeleteAddressResponse{}), nil
}
