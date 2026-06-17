package handler

import (
	"context"
	"log"
	"strings"
	"sync"

	gigv1 "git.xsenth.com/neosenth/vihi-gen-go/gig/v1"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"github.com/google/uuid"

	"vihi-user-service/internal/models"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"
)

type profileShareSummaryClient interface {
	GetUserRatingSummary(ctx context.Context, userID uuid.UUID) (*gigv1.UserRatingSummary, error)
	GetUserGigSummary(ctx context.Context, userID uuid.UUID) (*gigv1.UserGigSummary, error)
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

	ratingSummary := &gigv1.UserRatingSummary{}
	gigSummary := &gigv1.UserGigSummary{}
	if gigClient != nil {
		var wg sync.WaitGroup
		var ratingErr error
		var gigErr error

		wg.Add(2)
		go func() {
			defer wg.Done()
			ratingSummary, ratingErr = gigClient.GetUserRatingSummary(ctx, user.ID)
		}()
		go func() {
			defer wg.Done()
			gigSummary, gigErr = gigClient.GetUserGigSummary(ctx, user.ID)
		}()
		wg.Wait()

		if ratingErr != nil {
			log.Printf("profile share preview: rating summary lookup failed for user %s: %v", user.ID, ratingErr)
			ratingSummary = &gigv1.UserRatingSummary{}
		}
		if gigErr != nil {
			log.Printf("profile share preview: gig summary lookup failed for user %s: %v", user.ID, gigErr)
			gigSummary = &gigv1.UserGigSummary{UserId: user.ID.String()}
		}
	}

	resp := &userv1.GetProfileSharePreviewResponse{
		UserId:        user.ID.String(),
		Username:      user.Username,
		DisplayName:   notificationActorDisplayName(user),
		Bio:           getStringValue(user.Bio),
		AvatarUrl:     getStringValue(user.AvatarURL),
		FollowerCount: user.FollowerCount,
		AvgRating:     ratingSummary.GetAvgRating(),
		TotalRatings:  ratingSummary.GetTotalRatings(),
		GigsCount:     gigSummary.GetGigsCount(),
	}

	// Populate the shareable storefront preview when the previewed user is a provider.
	if profile, profErr := svc.GetProviderProfile(ctx, user.ID); profErr == nil && profile != nil {
		packages := svc.ListProviderServicePackages(ctx, user.ID)
		storefront := toProtoProviderStorefrontPreview(user, profile, packages)
		if storefront != nil {
			storefront.AvgRating = ratingSummary.GetAvgRating()
			storefront.TotalReviews = int32(ratingSummary.GetTotalRatings())
		}
		resp.Storefront = storefront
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
