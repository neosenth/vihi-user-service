package handler

import (
	"context"
	"strings"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"github.com/google/uuid"

	"vihi-user-service/internal/models"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"
)

func buildProfileSharePreview(
	ctx context.Context,
	svc *service.UserService,
	req *userv1.GetProfileSharePreviewRequest,
) (*userv1.GetProfileSharePreviewResponse, error) {
	user, err := loadProfileShareUser(ctx, svc, req)
	if err != nil {
		return nil, err
	}

	resp := &userv1.GetProfileSharePreviewResponse{
		UserId:        user.ID.String(),
		Username:      user.Username,
		DisplayName:   notificationActorDisplayName(user),
		Bio:           getStringValue(user.Bio),
		AvatarUrl:     getStringValue(user.AvatarURL),
		FollowerCount: user.FollowerCount,
	}

	// Populate the shareable storefront preview when the previewed user is a provider.
	if profile, profErr := svc.GetProviderProfile(ctx, user.ID); profErr == nil && profile != nil {
		packages := svc.ListProviderServicePackages(ctx, user.ID)
		resp.Storefront = toProtoProviderStorefrontPreview(user, profile, packages)
	}

	return resp, nil
}

func loadProfileShareUser(
	ctx context.Context,
	svc *service.UserService,
	req *userv1.GetProfileSharePreviewRequest,
) (*models.User, error) {
	if req == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "request is required", nil)
	}

	userID := strings.TrimSpace(req.GetUserId())
	username := strings.TrimSpace(req.GetUsername())
	if userID == "" && username == "" {
		return nil, errutil.NewInvalidArgumentError(
			ctx,
			"user_id or username is required",
			map[string]string{
				"user_id":  "provide user_id or username",
				"username": "provide username or user_id",
			},
		)
	}

	if userID != "" {
		parsedID, err := uuid.Parse(userID)
		if err != nil {
			return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"user_id": "must be a valid UUID"})
		}
		return svc.GetUser(ctx, parsedID)
	}

	return svc.GetUserByUsername(ctx, username)
}
