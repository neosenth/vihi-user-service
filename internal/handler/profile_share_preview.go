package handler

import (
	"context"
	"strings"

	gigv1 "git.xsenth.com/neosenth/vihi-gen-go/gig/v1"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"github.com/google/uuid"

	"vihi-user-service/internal/models"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"
)

type profileShareSummaryClient interface {
	GetUserRatingSummary(ctx context.Context, userID uuid.UUID) (*gigv1.UserRatingSummary, error)
}

func buildProfileSharePreview(
	ctx context.Context,
	svc *service.UserService,
	gigClient profileShareSummaryClient,
	req *userv1.GetProfileSharePreviewRequest,
) (*userv1.GetProfileSharePreviewResponse, error) {
	user, err := loadProfileShareUser(ctx, svc, req)
	if err != nil {
		return nil, err
	}

	summary := &gigv1.UserRatingSummary{}
	if gigClient != nil {
		summary, err = gigClient.GetUserRatingSummary(ctx, user.ID)
		if err != nil {
			return nil, err
		}
	}

	return &userv1.GetProfileSharePreviewResponse{
		UserId:        user.ID.String(),
		Username:      user.Username,
		DisplayName:   notificationActorDisplayName(user),
		Bio:           getStringValue(user.Bio),
		AvatarUrl:     getStringValue(user.AvatarURL),
		FollowerCount: user.FollowerCount,
		AvgRating:     summary.GetAvgRating(),
		TotalRatings:  summary.GetTotalRatings(),
		GigsDone:      summary.GetCompletedGigsAsWorker() + summary.GetCompletedGigsAsPoster(),
	}, nil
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
