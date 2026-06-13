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

	"vihi-user-service/internal/discoverysettings"
	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/service"
)

type fakeFeedDiscoverySettingsService struct {
	settings discoverysettings.Settings
	err      error
}

func (f *fakeFeedDiscoverySettingsService) GetFeedDiscoverySettings(_ context.Context, _ uuid.UUID) (discoverysettings.Settings, error) {
	if f.err != nil {
		return discoverysettings.Settings{}, f.err
	}
	return f.settings, nil
}

func (f *fakeFeedDiscoverySettingsService) UpdateFeedDiscoverySettings(
	_ context.Context,
	_ uuid.UUID,
	showOnlyNearbyGigs bool,
	gigRadiusKM int32,
) (discoverysettings.Settings, error) {
	if f.err != nil {
		return discoverysettings.Settings{}, f.err
	}
	f.settings = discoverysettings.Settings{
		ShowOnlyNearbyGigs: showOnlyNearbyGigs,
		GigRadiusKM:        gigRadiusKM,
		UpdatedAt:          time.Now().UTC(),
	}
	return f.settings, nil
}

func TestUserHandler_GetFeedDiscoverySettings_UsesAuthContext(t *testing.T) {
	h := mustNewUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{
		settings: discoverysettings.Settings{
			ShowOnlyNearbyGigs: true,
			GigRadiusKM:        25,
		},
	})
	ctx := middleware.SetUserContext(context.Background(), uuid.New().String(), models.RoleUser)

	resp, err := h.GetFeedDiscoverySettings(ctx, connect.NewRequest(&userv1.GetFeedDiscoverySettingsRequest{}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.True(t, resp.Msg.Settings.ShowOnlyNearbyGigs)
	assert.Equal(t, int32(25), resp.Msg.Settings.GigRadiusKm)
}

func TestUserHandler_GetFeedDiscoverySettings_RequiresAuth(t *testing.T) {
	h := mustNewUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{})

	resp, err := h.GetFeedDiscoverySettings(context.Background(), connect.NewRequest(&userv1.GetFeedDiscoverySettingsRequest{}))
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestUserHandler_UpdateFeedDiscoverySettings_RejectsMissingSettings(t *testing.T) {
	h := mustNewUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{})
	ctx := middleware.SetUserContext(context.Background(), uuid.New().String(), models.RoleUser)

	resp, err := h.UpdateFeedDiscoverySettings(ctx, connect.NewRequest(&userv1.UpdateFeedDiscoverySettingsRequest{}))
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUserHandler_UpdateFeedDiscoverySettings_RejectsInvalidRadius(t *testing.T) {
	h := mustNewUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{
		err: discoverysettings.ErrInvalidGigRadius,
	})
	ctx := middleware.SetUserContext(context.Background(), uuid.New().String(), models.RoleUser)

	resp, err := h.UpdateFeedDiscoverySettings(ctx, connect.NewRequest(&userv1.UpdateFeedDiscoverySettingsRequest{
		Settings: &userv1.FeedDiscoverySettings{
			ShowOnlyNearbyGigs: true,
			GigRadiusKm:        42,
		},
	}))
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUserHandler_UpdateFeedDiscoverySettings_ReturnsUpdatedSettings(t *testing.T) {
	h := mustNewUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{})
	ctx := middleware.SetUserContext(context.Background(), uuid.New().String(), models.RoleUser)

	resp, err := h.UpdateFeedDiscoverySettings(ctx, connect.NewRequest(&userv1.UpdateFeedDiscoverySettingsRequest{
		Settings: &userv1.FeedDiscoverySettings{
			ShowOnlyNearbyGigs: true,
			GigRadiusKm:        50,
		},
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.True(t, resp.Msg.Settings.ShowOnlyNearbyGigs)
	assert.Equal(t, int32(50), resp.Msg.Settings.GigRadiusKm)
}

func mustNewUserHandlerWithDiscoveryService(
	t *testing.T,
	discoveryService feedDiscoverySettingsService,
) *UserHandler {
	t.Helper()
	cfg := service.DefaultTestConfig()
	svc, _ := mustNewUserServiceForHandlerWithFakes(t, cfg)
	return NewUserHandler(svc, nil, discoveryService, fakeProfileShareSummaryClient{}, cfg, nil)
}
