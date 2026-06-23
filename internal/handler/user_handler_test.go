package handler

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gigv1 "git.xsenth.com/neosenth/vihi-gen-go/gig/v1"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/discoverysettings"
	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/auth"
)

func TestUserHandler_GetUser_InvalidUUID(t *testing.T) {
	h := mustNewUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetUserRequest{Id: "not-a-uuid"})
	resp, err := h.GetUser(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUserHandler_GetUser_NotFound(t *testing.T) {
	h := mustNewUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetUserRequest{Id: uuid.New().String()})
	resp, err := h.GetUser(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
}

func TestUserHandler_GetUser_Success(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	ctx := context.Background()
	u := &models.User{
		ID: uuid.New(), Username: "bob", Email: strPtr("bob@example.com"),
		Role: models.RoleUser, Verified: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, userRepo.Create(ctx, u))
	req := connect.NewRequest(&userv1.GetUserRequest{Id: u.ID.String()})
	resp, err := h.GetUser(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, u.ID.String(), resp.Msg.User.Id)
	assert.Equal(t, "bob", resp.Msg.User.Username)
}

func TestUserHandler_GetMe_NoAuth(t *testing.T) {
	h := mustNewUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetMeRequest{})
	resp, err := h.GetMe(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUserHandler_GetMe_Success(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	userID := uuid.New()
	ctx := middleware.SetUserContext(context.Background(), userID.String(), models.RoleUser)
	u := &models.User{
		ID: userID, Username: "me", Email: strPtr("me@example.com"),
		Role: models.RoleUser, Verified: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, userRepo.Create(ctx, u))
	req := connect.NewRequest(&userv1.GetMeRequest{})
	resp, err := h.GetMe(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, userID.String(), resp.Msg.User.Id)
}

func TestUserHandler_UpdateUser_DateOfBirthAcceptsAdultDOB(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	ctx := context.Background()
	userID := uuid.New()
	u := &models.User{
		ID: userID, Username: "adult", Email: strPtr("adult@example.com"),
		Role: models.RoleUser, Verified: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, userRepo.Create(ctx, u))

	dob := adultCutoffDate(time.Now()).Format("2006-01-02")
	resp, err := h.UpdateUser(ctx, connect.NewRequest(&userv1.UpdateUserRequest{
		Id:          userID.String(),
		DateOfBirth: &dob,
	}))

	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, dob, resp.Msg.User.DateOfBirth)
}

func TestUserHandler_UpdateUser_DateOfBirthRejectsInvalidValues(t *testing.T) {
	cases := map[string]string{
		"invalid format": "05-23-2000",
		"future date":    dateOnlyUTC(time.Now()).AddDate(0, 0, 1).Format("2006-01-02"),
		"under 18":       adultCutoffDate(time.Now()).AddDate(0, 0, 1).Format("2006-01-02"),
	}

	for name, dob := range cases {
		t.Run(name, func(t *testing.T) {
			h, userRepo := mustNewUserHandlerWithFakes(t)
			ctx := context.Background()
			userID := uuid.New()
			u := &models.User{
				ID: userID, Username: "notadult", Email: strPtr("notadult@example.com"),
				Role: models.RoleUser, Verified: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
			}
			require.NoError(t, userRepo.Create(ctx, u))

			resp, err := h.UpdateUser(ctx, connect.NewRequest(&userv1.UpdateUserRequest{
				Id:          userID.String(),
				DateOfBirth: &dob,
			}))

			require.Error(t, err)
			assert.Nil(t, resp)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

func TestUserHandler_GetUserByUsername_EmptyUsername(t *testing.T) {
	h := mustNewUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetUserByUsernameRequest{})
	resp, err := h.GetUserByUsername(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUserHandler_CheckUsernameAvailability_Success(t *testing.T) {
	h := mustNewUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.CheckUsernameAvailabilityRequest{Username: "availableuser99"})
	resp, err := h.CheckUsernameAvailability(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.True(t, resp.Msg.Available)
}

func TestUserHandler_GetProfileSharePreview_ByUserID(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	ctx := context.Background()
	userID := uuid.New()
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        userID,
		Username:  "preview-user",
		FirstName: strPtr("Preview"),
		LastName:  strPtr("User"),
		Bio:       strPtr("Hello there"),
		AvatarURL: strPtr("https://cdn.example.com/avatar.jpg"),
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))

	resp, err := h.GetProfileSharePreview(ctx, connect.NewRequest(&userv1.GetProfileSharePreviewRequest{
		UserId: userID.String(),
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, userID.String(), resp.Msg.UserId)
	assert.Equal(t, "preview-user", resp.Msg.Username)
	assert.Equal(t, "Preview User", resp.Msg.DisplayName)
	assert.Equal(t, "Hello there", resp.Msg.Bio)
	assert.Equal(t, "https://cdn.example.com/avatar.jpg", resp.Msg.AvatarUrl)
	assert.Equal(t, float32(4.8), resp.Msg.AvgRating)
	assert.Equal(t, int32(12), resp.Msg.TotalRatings)
	assert.Equal(t, int32(10), resp.Msg.GigsCount)
}

func TestUserHandler_SearchUsers_EmptyQuery(t *testing.T) {
	h := mustNewUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.SearchUsersRequest{Query: ""})
	resp, err := h.SearchUsers(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestUserHandler_FollowUser_UsesAuthContext(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	actorID := uuid.New()
	targetID := uuid.New()
	ctx := middleware.SetUserContext(context.Background(), actorID.String(), models.RoleUser)
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID: actorID, Username: "actor", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID: targetID, Username: "target", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))

	req := connect.NewRequest(&userv1.FollowUserRequest{TargetUserId: targetID.String()})
	resp, err := h.FollowUser(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.True(t, resp.Msg.Success)
}

func TestUserHandler_FollowUser_MissingAuth(t *testing.T) {
	h := mustNewUserHandler(t)
	req := connect.NewRequest(&userv1.FollowUserRequest{TargetUserId: uuid.New().String()})
	resp, err := h.FollowUser(context.Background(), req)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestUserHandler_GetBlockStatus_ReturnsDirectionalFlags(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	ctx := context.Background()
	requesterID := uuid.New()
	targetID := uuid.New()

	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        requesterID,
		Username:  "requester",
		Role:      models.RoleUser,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        targetID,
		Username:  "target",
		Role:      models.RoleUser,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))
	require.NoError(t, h.service.BlockUser(ctx, requesterID, targetID))

	resp, err := h.GetBlockStatus(ctx, connect.NewRequest(&userv1.GetBlockStatusRequest{
		RequesterId:  requesterID.String(),
		TargetUserId: targetID.String(),
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.True(t, resp.Msg.Blocked)
	assert.True(t, resp.Msg.RequesterBlockedTarget)
	assert.False(t, resp.Msg.TargetBlockedRequester)
}

func TestUserHandler_UnfollowUser_UsesAuthContext(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	actorID := uuid.New()
	targetID := uuid.New()
	ctx := middleware.SetUserContext(context.Background(), actorID.String(), models.RoleUser)
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID: actorID, Username: "actor", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID: targetID, Username: "target", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))
	require.NoError(t, h.service.FollowUser(ctx, actorID, targetID))

	req := connect.NewRequest(&userv1.UnfollowUserRequest{TargetUserId: targetID.String()})
	resp, err := h.UnfollowUser(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.True(t, resp.Msg.Success)
}

func TestInternalUserServiceHandler_ValidateToken_Invalid(t *testing.T) {
	ih := mustNewInternalUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.ValidateTokenRequest{Token: "invalid"})
	resp, err := ih.ValidateToken(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.False(t, resp.Msg.Valid)
}

func TestUserHandler_RequestAccountDeletion_UsesAuthContext(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	userID := uuid.New()
	ctx := middleware.SetUserContext(context.Background(), userID.String(), models.RoleUser)
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        userID,
		Username:  "delete_me",
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))

	resp, err := h.RequestAccountDeletion(ctx, connect.NewRequest(&userv1.RequestAccountDeletionRequest{
		UserId: uuid.NewString(),
	}))
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	resp, err = h.RequestAccountDeletion(ctx, connect.NewRequest(&userv1.RequestAccountDeletionRequest{}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.True(t, resp.Msg.Success)

	got, err := userRepo.GetByID(ctx, userID)
	require.NoError(t, err)
	assert.True(t, got.DeletionPending)
	assert.NotNil(t, got.DeletionScheduledAt)
}

func TestInternalUserServiceHandler_GetUser_InvalidUUID(t *testing.T) {
	ih := mustNewInternalUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetUserRequest{Id: "bad"})
	resp, err := ih.GetUser(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestInternalUserServiceHandler_GetUsersBatch_Empty(t *testing.T) {
	ih := mustNewInternalUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetUsersBatchRequest{})
	resp, err := ih.GetUsersBatch(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Nil(t, resp.Msg.Users)
}

func TestInternalUserServiceHandler_GetUserByUsername_Empty(t *testing.T) {
	ih := mustNewInternalUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetUserByUsernameRequest{})
	resp, err := ih.GetUserByUsername(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
}

func TestInternalUserServiceHandler_GetProfileSharePreview_ByUsername(t *testing.T) {
	ih, userRepo := mustNewInternalUserHandlerWithFakes(t)
	ctx := context.Background()
	userID := uuid.New()
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        userID,
		Username:  "worker123",
		Role:      models.RoleUser,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))

	resp, err := ih.GetProfileSharePreview(ctx, connect.NewRequest(&userv1.GetProfileSharePreviewRequest{
		Username: "worker123",
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, userID.String(), resp.Msg.UserId)
	assert.Equal(t, "worker123", resp.Msg.Username)
	assert.Equal(t, "worker123", resp.Msg.DisplayName)
	assert.Equal(t, float32(4.8), resp.Msg.AvgRating)
	assert.Equal(t, int32(10), resp.Msg.GigsCount)
}

func TestBuildProfileSharePreview_ToleratesSummaryLookupFailures(t *testing.T) {
	h, userRepo := mustNewUserHandlerWithFakes(t)
	svc := h.service
	ctx := context.Background()
	userID := uuid.New()
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        userID,
		Username:  "preview-fallback",
		FirstName: strPtr("Preview"),
		LastName:  strPtr("Fallback"),
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))

	resp, err := buildProfileSharePreview(
		ctx,
		svc,
		flakyProfileShareSummaryClient{
			ratingErr: errors.New("rating unavailable"),
			gigErr:    errors.New("gigs unavailable"),
		},
		&userv1.GetProfileSharePreviewRequest{UserId: userID.String()},
	)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, userID.String(), resp.UserId)
	assert.Equal(t, float32(0), resp.AvgRating)
	assert.Equal(t, int32(0), resp.TotalRatings)
	assert.Equal(t, int32(0), resp.GigsCount)
}

func TestInternalUserServiceHandler_SearchUsers_EmptyQuery(t *testing.T) {
	ih := mustNewInternalUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.SearchUsersRequest{})
	resp, err := ih.SearchUsers(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
}

func TestInternalUserServiceHandler_GetFollowers_InvalidUUID(t *testing.T) {
	ih := mustNewInternalUserHandler(t)
	ctx := context.Background()
	req := connect.NewRequest(&userv1.GetFollowersRequest{UserId: "bad"})
	resp, err := ih.GetFollowers(ctx, req)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestInternalUserServiceHandler_GetFollowers_ReturnsFollowers(t *testing.T) {
	ih, userRepo := mustNewInternalUserHandlerWithFakes(t)
	ctx := context.Background()

	targetID := uuid.New()
	followerID := uuid.New()

	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        targetID,
		Username:  "target",
		Role:      models.RoleUser,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        followerID,
		Username:  "follower",
		Role:      models.RoleUser,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))
	require.NoError(t, ih.service.FollowUser(ctx, followerID, targetID))

	resp, err := ih.GetFollowers(ctx, connect.NewRequest(&userv1.GetFollowersRequest{
		UserId: targetID.String(),
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Len(t, resp.Msg.Followers, 1)
	assert.Equal(t, followerID.String(), resp.Msg.Followers[0].Id)
}

func TestInternalUserServiceHandler_BatchGetFollowRelationships_ReturnsBidirectionalState(t *testing.T) {
	ih, userRepo := mustNewInternalUserHandlerWithFakes(t)
	ctx := context.Background()

	viewerID := uuid.New()
	followingOnlyID := uuid.New()
	followerOnlyID := uuid.New()
	mutualID := uuid.New()

	for _, user := range []*models.User{
		{ID: viewerID, Username: "viewer", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: followingOnlyID, Username: "following-only", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: followerOnlyID, Username: "follower-only", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: mutualID, Username: "mutual", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()},
	} {
		require.NoError(t, userRepo.Create(ctx, user))
	}

	require.NoError(t, ih.service.FollowUser(ctx, viewerID, followingOnlyID))
	require.NoError(t, ih.service.FollowUser(ctx, followerOnlyID, viewerID))
	require.NoError(t, ih.service.FollowUser(ctx, viewerID, mutualID))
	require.NoError(t, ih.service.FollowUser(ctx, mutualID, viewerID))

	resp, err := ih.BatchGetFollowRelationships(ctx, connect.NewRequest(&userv1.BatchGetFollowRelationshipsRequest{
		ViewerId: viewerID.String(),
		TargetUserIds: []string{
			followingOnlyID.String(),
			followerOnlyID.String(),
			mutualID.String(),
		},
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Len(t, resp.Msg.Relationships, 3)

	byID := make(map[string]*userv1.FollowRelationship, len(resp.Msg.Relationships))
	for _, rel := range resp.Msg.Relationships {
		byID[rel.GetUserId()] = rel
	}

	assert.True(t, byID[followingOnlyID.String()].GetIsFollowing())
	assert.False(t, byID[followingOnlyID.String()].GetFollowsViewer())
	assert.False(t, byID[followerOnlyID.String()].GetIsFollowing())
	assert.True(t, byID[followerOnlyID.String()].GetFollowsViewer())
	assert.True(t, byID[mutualID.String()].GetIsFollowing())
	assert.True(t, byID[mutualID.String()].GetFollowsViewer())
}

func TestInternalUserServiceHandler_GetFeedDiscoverySettings_InvalidUUID(t *testing.T) {
	ih := mustNewInternalUserHandler(t)
	ctx := context.Background()

	resp, err := ih.GetFeedDiscoverySettings(ctx, connect.NewRequest(&userv1.InternalGetFeedDiscoverySettingsRequest{
		UserId: "bad",
	}))
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestInternalUserServiceHandler_GetFeedDiscoverySettings_ReturnsDefaultsWhenMissing(t *testing.T) {
	ih, _ := mustNewInternalUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{
		settings: discoverysettings.Settings{
			ShowOnlyNearbyGigs: false,
			GigRadiusKM:        discoverysettings.DefaultGigRadiusKM,
		},
	})
	ctx := context.Background()
	userID := uuid.New()

	resp, err := ih.GetFeedDiscoverySettings(ctx, connect.NewRequest(&userv1.InternalGetFeedDiscoverySettingsRequest{
		UserId: userID.String(),
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotNil(t, resp.Msg.Settings)
	assert.False(t, resp.Msg.Settings.ShowOnlyNearbyGigs)
	assert.Equal(t, discoverysettings.DefaultGigRadiusKM, resp.Msg.Settings.GigRadiusKm)
}

func TestInternalUserServiceHandler_GetFeedDiscoverySettings_ReturnsPersistedSettings(t *testing.T) {
	ih, _ := mustNewInternalUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{
		settings: discoverysettings.Settings{
			ShowOnlyNearbyGigs: true,
			GigRadiusKM:        25,
		},
	})
	ctx := context.Background()
	userID := uuid.New()

	resp, err := ih.GetFeedDiscoverySettings(ctx, connect.NewRequest(&userv1.InternalGetFeedDiscoverySettingsRequest{
		UserId: userID.String(),
	}))
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotNil(t, resp.Msg.Settings)
	assert.True(t, resp.Msg.Settings.ShowOnlyNearbyGigs)
	assert.Equal(t, int32(25), resp.Msg.Settings.GigRadiusKm)
}

func mustNewUserHandler(t *testing.T) *UserHandler {
	h, _ := mustNewUserHandlerWithFakes(t)
	return h
}

// mustNewUserHandlerWithFakes returns the handler and the fake user repo for seeding data.
func mustNewUserHandlerWithFakes(t *testing.T) (*UserHandler, *service.FakeUserRepo) {
	t.Helper()
	cfg := service.DefaultTestConfig()
	svc, userRepo := mustNewUserServiceForHandlerWithFakes(t, cfg)
	return NewUserHandler(svc, nil, nil, fakeProfileShareSummaryClient{}, cfg, nil), userRepo
}

func mustNewInternalUserHandler(t *testing.T) *InternalUserServiceHandler {
	h, _ := mustNewInternalUserHandlerWithFakes(t)
	return h
}

func mustNewInternalUserHandlerWithFakes(t *testing.T) (*InternalUserServiceHandler, *service.FakeUserRepo) {
	return mustNewInternalUserHandlerWithDiscoveryService(t, &fakeFeedDiscoverySettingsService{})
}

func mustNewInternalUserHandlerWithDiscoveryService(
	t *testing.T,
	discoveryService feedDiscoverySettingsService,
) (*InternalUserServiceHandler, *service.FakeUserRepo) {
	t.Helper()
	cfg := service.DefaultTestConfig()
	svc, userRepo := mustNewUserServiceForHandlerWithFakes(t, cfg)
	return NewInternalUserServiceHandler(svc, nil, discoveryService, fakeProfileShareSummaryClient{}, cfg, nil), userRepo
}

func mustNewUserServiceForHandlerWithFakes(t *testing.T, cfg *config.Config) (*service.UserService, *service.FakeUserRepo) {
	t.Helper()
	userRepo := service.NewFakeUserRepo()
	sessionRepo := service.NewFakeSessionRepo()
	sessionCache := service.NewFakeSessionCache()
	followRepo := service.NewFakeFollowRepo(userRepo)
	otpRepo := service.NewFakeOTPRepo()
	phoneOTPRepo := service.NewFakePhoneOTPRepo()
	blockRepo := service.NewFakeBlockRepo(userRepo)
	jwtManager := auth.NewJWTManager("test-jwt-secret-32-chars-long!!", 15*time.Minute, 7*24*time.Hour)
	s3Client := s3.New(s3.Options{Region: "us-east-1"})
	svc := service.NewUserService(
		userRepo, sessionRepo, sessionCache, followRepo, otpRepo, phoneOTPRepo, blockRepo,
		jwtManager, &service.MockGoogleOAuth{}, &service.MockPublisher{}, s3Client, nil, cfg,
	)
	svc.SetSupportTicketDependencies(service.NewFakeSupportTicketRepo(), service.NewFakeSupportUploadSessionCache())
	svc.SetProviderAccountDependencies(
		service.NewFakeProviderProfileRepo(), service.NewFakeServicePackageRepo(),
		service.NewFakeSavedProviderRepo(), service.NewFakeClientAddressRepo(),
	)
	svc.SetServiceabilityDependencies(service.NewFakeServedAreaRepoBengaluru())
	return svc, userRepo
}

func strPtr(s string) *string { return &s }

type fakeProfileShareSummaryClient struct{}

type flakyProfileShareSummaryClient struct {
	ratingErr error
	gigErr    error
}

func (fakeProfileShareSummaryClient) GetUserRatingSummary(_ context.Context, userID uuid.UUID) (*gigv1.UserRatingSummary, error) {
	return &gigv1.UserRatingSummary{
		UserId:                userID.String(),
		AvgRating:             4.8,
		TotalRatings:          12,
		CompletedGigsAsPro:    6,
		CompletedGigsAsClient: 3,
	}, nil
}

func (fakeProfileShareSummaryClient) GetUserGigSummary(_ context.Context, userID uuid.UUID) (*gigv1.UserGigSummary, error) {
	return &gigv1.UserGigSummary{
		UserId:                  userID.String(),
		PostedGigsCount:         4,
		CompletedGigsAsProCount: 6,
		GigsCount:               10,
	}, nil
}

func (f flakyProfileShareSummaryClient) GetUserRatingSummary(_ context.Context, userID uuid.UUID) (*gigv1.UserRatingSummary, error) {
	if f.ratingErr != nil {
		return nil, f.ratingErr
	}
	return &gigv1.UserRatingSummary{UserId: userID.String()}, nil
}

func (f flakyProfileShareSummaryClient) GetUserGigSummary(_ context.Context, userID uuid.UUID) (*gigv1.UserGigSummary, error) {
	if f.gigErr != nil {
		return nil, f.gigErr
	}
	return &gigv1.UserGigSummary{UserId: userID.String()}, nil
}
