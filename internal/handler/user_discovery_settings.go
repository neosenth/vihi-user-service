package handler

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"

	"vihi-user-service/internal/discoverysettings"
	"vihi-user-service/pkg/errutil"
)

const allowedGigRadiusKMMessage = "must be one of 25, 50, 75, 100, 125, 150, 175, 200"

func discoverySettingsServiceOrError(
	ctx context.Context,
	service feedDiscoverySettingsService,
) (feedDiscoverySettingsService, error) {
	if service == nil {
		return nil, errutil.NewInternalError(ctx, "feed discovery settings service unavailable")
	}
	return service, nil
}

func feedDiscoverySettingsToProto(settings discoverysettings.Settings) *userv1.FeedDiscoverySettings {
	return &userv1.FeedDiscoverySettings{
		ShowOnlyNearbyGigs: settings.ShowOnlyNearbyGigs,
		GigRadiusKm:        settings.GigRadiusKM,
	}
}

func (h *UserHandler) GetFeedDiscoverySettings(
	ctx context.Context,
	req *connect.Request[userv1.GetFeedDiscoverySettingsRequest],
) (*connect.Response[userv1.GetFeedDiscoverySettingsResponse], error) {
	_ = req
	discoverySettingsService, err := discoverySettingsServiceOrError(ctx, h.discoverySettingsService)
	if err != nil {
		return nil, err
	}
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := discoverySettingsService.GetFeedDiscoverySettings(ctx, userID)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	return connect.NewResponse(&userv1.GetFeedDiscoverySettingsResponse{
		Settings: feedDiscoverySettingsToProto(settings),
	}), nil
}

func (h *UserHandler) UpdateFeedDiscoverySettings(
	ctx context.Context,
	req *connect.Request[userv1.UpdateFeedDiscoverySettingsRequest],
) (*connect.Response[userv1.UpdateFeedDiscoverySettingsResponse], error) {
	discoverySettingsService, err := discoverySettingsServiceOrError(ctx, h.discoverySettingsService)
	if err != nil {
		return nil, err
	}
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.Settings == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "settings are required", map[string]string{
			"settings": "required",
		})
	}

	gigRadiusKM := req.Msg.Settings.GigRadiusKm
	settings, err := discoverySettingsService.UpdateFeedDiscoverySettings(
		ctx,
		userID,
		req.Msg.Settings.ShowOnlyNearbyGigs,
		gigRadiusKM,
	)
	if err != nil {
		if errors.Is(err, discoverysettings.ErrInvalidGigRadius) {
			return nil, errutil.NewInvalidArgumentError(ctx, "invalid gig radius", map[string]string{
				"settings.gigRadiusKm": allowedGigRadiusKMMessage,
			})
		}
		if strings.TrimSpace(err.Error()) != "" {
			return nil, errutil.NewInternalError(ctx, err.Error())
		}
		return nil, errutil.NewInternalError(ctx, "could not update feed discovery settings")
	}

	return connect.NewResponse(&userv1.UpdateFeedDiscoverySettingsResponse{
		Settings: feedDiscoverySettingsToProto(settings),
	}), nil
}
