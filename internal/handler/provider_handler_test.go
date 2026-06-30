package handler

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"

	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/service"
)

func authedCtx(userID uuid.UUID) context.Context {
	return middleware.SetUserContext(context.Background(), userID.String(), models.RoleUser)
}

func seedHandlerUser(t *testing.T, userRepo *service.FakeUserRepo, username string) *models.User {
	t.Helper()
	u := &models.User{
		ID:        uuid.New(),
		Username:  username,
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	require.NoError(t, userRepo.Create(context.Background(), u))
	return u
}

func TestHandler_BecomeProvider_RequiresAuth(t *testing.T) {
	h := mustNewUserHandler(t)
	_, err := h.BecomeProvider(context.Background(), connect.NewRequest(&userv1.BecomeProviderRequest{}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestHandler_BecomeProvider_GetMyProviderProfile_RoundTrip(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	user := seedHandlerUser(t, userRepo, "pro_h1")
	ctx := authedCtx(user.ID)

	becomeResp, err := h.BecomeProvider(ctx, connect.NewRequest(&userv1.BecomeProviderRequest{
		CategoryIds: []string{"cat-1"},
		ServiceArea: &userv1.ServiceArea{City: "Pune", RadiusKm: 15},
		Headline:    "Event pro",
	}))
	require.NoError(t, err)
	require.NotNil(t, becomeResp.Msg.ProviderProfile)
	// BecomeProvider only saves a draft (ONBOARDING); promotion to PENDING_REVIEW is
	// the explicit, identity-verified SubmitProviderApplication step.
	assert.Equal(t, userv1.ProviderStatus_PROVIDER_STATUS_ONBOARDING, becomeResp.Msg.ProviderProfile.Status)
	assert.Equal(t, []string{"cat-1"}, becomeResp.Msg.ProviderProfile.CategoryIds)
	require.NotNil(t, becomeResp.Msg.ProviderProfile.ServiceArea)
	assert.Equal(t, "Pune", becomeResp.Msg.ProviderProfile.ServiceArea.City)

	getResp, err := h.GetMyProviderProfile(ctx, connect.NewRequest(&userv1.GetMyProviderProfileRequest{}))
	require.NoError(t, err)
	require.NotNil(t, getResp.Msg.ProviderProfile)
	assert.Equal(t, "Event pro", getResp.Msg.ProviderProfile.Headline)
}

func TestHandler_UpsertServicePackage_ListMyServicePackages(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	user := seedHandlerUser(t, userRepo, "pro_h2")
	ctx := authedCtx(user.ID)

	upResp, err := h.UpsertServicePackage(ctx, connect.NewRequest(&userv1.UpsertServicePackageRequest{
		ServicePackage: &userv1.ServicePackage{
			CategoryId:      "cat-2",
			SubcategoryId:   "sub-2",
			Title:           "Anniversary Package",
			PriceMinor:      1200000,
			Currency:        "INR",
			DurationMinutes: 120,
			Perks:           []string{"Premium kit", "Aftercare"},
			Active:          true,
		},
	}))
	require.NoError(t, err)
	require.NotNil(t, upResp.Msg.ServicePackage)
	assert.NotEmpty(t, upResp.Msg.ServicePackage.Id)
	assert.Equal(t, user.ID.String(), upResp.Msg.ServicePackage.ProviderId)
	assert.Equal(t, "sub-2", upResp.Msg.ServicePackage.SubcategoryId)
	assert.EqualValues(t, 120, upResp.Msg.ServicePackage.DurationMinutes)
	assert.Equal(t, []string{"Premium kit", "Aftercare"}, upResp.Msg.ServicePackage.Perks)

	listResp, err := h.ListMyServicePackages(ctx, connect.NewRequest(&userv1.ListMyServicePackagesRequest{}))
	require.NoError(t, err)
	require.Len(t, listResp.Msg.Packages, 1)
	assert.Equal(t, "Anniversary Package", listResp.Msg.Packages[0].Title)

	// Delete it.
	_, err = h.DeleteServicePackage(ctx, connect.NewRequest(&userv1.DeleteServicePackageRequest{
		PackageId: upResp.Msg.ServicePackage.Id,
	}))
	require.NoError(t, err)

	listResp, err = h.ListMyServicePackages(ctx, connect.NewRequest(&userv1.ListMyServicePackagesRequest{}))
	require.NoError(t, err)
	assert.Empty(t, listResp.Msg.Packages)
}

func TestHandler_SaveProvider_ListSavedProviders(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	client := seedHandlerUser(t, userRepo, "client_h1")
	provider := seedHandlerUser(t, userRepo, "provider_h1")
	ctx := authedCtx(client.ID)

	// Make the saved provider an actual provider so the storefront facet is set.
	provCtx := authedCtx(provider.ID)
	_, err := h.BecomeProvider(provCtx, connect.NewRequest(&userv1.BecomeProviderRequest{
		CategoryIds: []string{"cat-x"},
		ServiceArea: &userv1.ServiceArea{City: "Delhi", RadiusKm: 10},
	}))
	require.NoError(t, err)

	_, err = h.SaveProvider(ctx, connect.NewRequest(&userv1.SaveProviderRequest{
		ProviderId: provider.ID.String(),
	}))
	require.NoError(t, err)

	listResp, err := h.ListSavedProviders(ctx, connect.NewRequest(&userv1.ListSavedProvidersRequest{}))
	require.NoError(t, err)
	require.Len(t, listResp.Msg.Providers, 1)
	assert.Equal(t, provider.ID.String(), listResp.Msg.Providers[0].Id)
	// PublicUser entries carry the provider facet.
	assert.True(t, listResp.Msg.Providers[0].IsProvider)
	require.NotNil(t, listResp.Msg.Providers[0].ProviderProfile)
	assert.EqualValues(t, 1, listResp.Msg.Pagination.TotalItems)

	_, err = h.UnsaveProvider(ctx, connect.NewRequest(&userv1.UnsaveProviderRequest{
		ProviderId: provider.ID.String(),
	}))
	require.NoError(t, err)
	listResp, err = h.ListSavedProviders(ctx, connect.NewRequest(&userv1.ListSavedProvidersRequest{}))
	require.NoError(t, err)
	assert.Empty(t, listResp.Msg.Providers)
}

func TestHandler_UpsertAddress_ListAddresses(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	user := seedHandlerUser(t, userRepo, "client_h2")
	ctx := authedCtx(user.ID)

	upResp, err := h.UpsertAddress(ctx, connect.NewRequest(&userv1.UpsertAddressRequest{
		Address: &userv1.ClientAddress{
			Label:     "Home",
			Line1:     "42 Galaxy Rd",
			City:      "Pune",
			IsDefault: true,
		},
	}))
	require.NoError(t, err)
	require.NotNil(t, upResp.Msg.Address)
	assert.NotEmpty(t, upResp.Msg.Address.Id)
	assert.True(t, upResp.Msg.Address.IsDefault)

	listResp, err := h.ListAddresses(ctx, connect.NewRequest(&userv1.ListAddressesRequest{}))
	require.NoError(t, err)
	require.Len(t, listResp.Msg.Addresses, 1)
	assert.Equal(t, "42 Galaxy Rd", listResp.Msg.Addresses[0].Line1)

	_, err = h.DeleteAddress(ctx, connect.NewRequest(&userv1.DeleteAddressRequest{
		AddressId: upResp.Msg.Address.Id,
	}))
	require.NoError(t, err)
	listResp, err = h.ListAddresses(ctx, connect.NewRequest(&userv1.ListAddressesRequest{}))
	require.NoError(t, err)
	assert.Empty(t, listResp.Msg.Addresses)
}

func TestHandler_GetMe_IncludesProviderProfile(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	user := seedHandlerUser(t, userRepo, "me_provider")
	ctx := authedCtx(user.ID)

	_, err := h.BecomeProvider(ctx, connect.NewRequest(&userv1.BecomeProviderRequest{
		CategoryIds: []string{"cat-1"},
		ServiceArea: &userv1.ServiceArea{City: "Pune", RadiusKm: 12},
		Headline:    "My storefront",
	}))
	require.NoError(t, err)

	resp, err := h.GetMe(ctx, connect.NewRequest(&userv1.GetMeRequest{}))
	require.NoError(t, err)
	require.NotNil(t, resp.Msg.User)
	assert.True(t, resp.Msg.User.IsProvider)
	require.NotNil(t, resp.Msg.User.ProviderProfile)
	assert.Equal(t, "My storefront", resp.Msg.User.ProviderProfile.Headline)
}

func TestHandler_GetMe_NonProviderHasNoProfile(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	user := seedHandlerUser(t, userRepo, "me_plain")
	ctx := authedCtx(user.ID)

	resp, err := h.GetMe(ctx, connect.NewRequest(&userv1.GetMeRequest{}))
	require.NoError(t, err)
	require.NotNil(t, resp.Msg.User)
	assert.False(t, resp.Msg.User.IsProvider)
	assert.Nil(t, resp.Msg.User.ProviderProfile)
}

func TestHandler_GetUser_IncludesProviderProfile(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	provider := seedHandlerUser(t, userRepo, "public_provider")
	provCtx := authedCtx(provider.ID)
	_, err := h.BecomeProvider(provCtx, connect.NewRequest(&userv1.BecomeProviderRequest{
		CategoryIds: []string{"cat-7"},
		ServiceArea: &userv1.ServiceArea{City: "Goa", RadiusKm: 8},
	}))
	require.NoError(t, err)

	resp, err := h.GetUser(context.Background(), connect.NewRequest(&userv1.GetUserRequest{Id: provider.ID.String()}))
	require.NoError(t, err)
	require.NotNil(t, resp.Msg.User)
	assert.True(t, resp.Msg.User.IsProvider)
	require.NotNil(t, resp.Msg.User.ProviderProfile)
	assert.Equal(t, userv1.ProviderStatus_PROVIDER_STATUS_ONBOARDING, resp.Msg.User.ProviderProfile.Status)
}

func TestHandler_GetProfileSharePreview_IncludesStorefront(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	provider := seedHandlerUser(t, userRepo, "storefront_provider")
	provCtx := authedCtx(provider.ID)

	_, err := h.BecomeProvider(provCtx, connect.NewRequest(&userv1.BecomeProviderRequest{
		CategoryIds: []string{"cat-3"},
		ServiceArea: &userv1.ServiceArea{City: "Pune", RadiusKm: 20},
		Headline:    "Top decorator",
	}))
	require.NoError(t, err)
	_, err = h.UpsertServicePackage(provCtx, connect.NewRequest(&userv1.UpsertServicePackageRequest{
		ServicePackage: &userv1.ServicePackage{
			SubcategoryId:   "sub-3",
			Title:           "Basic",
			PriceMinor:      300000,
			Currency:        "INR",
			DurationMinutes: 60,
			Active:          true,
		},
	}))
	require.NoError(t, err)

	resp, err := h.GetProfileSharePreview(context.Background(), connect.NewRequest(&userv1.GetProfileSharePreviewRequest{
		UserId: provider.ID.String(),
	}))
	require.NoError(t, err)
	require.NotNil(t, resp.Msg.Storefront)
	assert.Equal(t, provider.ID.String(), resp.Msg.Storefront.UserId)
	assert.Equal(t, "Top decorator", resp.Msg.Storefront.Headline)
	assert.EqualValues(t, 300000, resp.Msg.Storefront.StartingPriceMinor)
	assert.Equal(t, "INR", resp.Msg.Storefront.Currency)
}
