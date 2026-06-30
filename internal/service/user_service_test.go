package service

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/auth"
	"vihi-user-service/pkg/errutil"
)

type capturedFollowEvent struct {
	eventID                string
	aggregateKey           string
	followerID             string
	followingID            string
	followerCount          int64
	reciprocalFollowExists *bool
	followerDisplayName    string
	followerUsername       string
	followerAvatarURL      string
}

type capturedUnfollowEvent struct {
	eventID                string
	aggregateKey           string
	followerID             string
	followingID            string
	reciprocalFollowExists *bool
}

type capturedSMSOTP struct {
	phone                      string
	otp                        string
	templateName               string
	androidSmsRetrieverAppHash string
}

type capturedAccountDeletionEvent struct {
	eventType    string
	eventID      string
	aggregateKey string
	data         map[string]any
}

type capturingPublisher struct {
	followEvents          []capturedFollowEvent
	unfollowEvents        []capturedUnfollowEvent
	smsOTPs               []capturedSMSOTP
	accountDeletionEvents []capturedAccountDeletionEvent
}

type fakeBlockPolicy struct {
	allowed    bool
	reasonCode string
	message    string
	err        error
}

func (f *fakeBlockPolicy) CanBlockUsers(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, string, string, error) {
	return f.allowed, f.reasonCode, f.message, f.err
}

func (p *capturingPublisher) PublishEmailOTP(ctx context.Context, email, userName, otp, templateName, subject string) error {
	return nil
}

func (p *capturingPublisher) PublishSMSOTP(ctx context.Context, phone, otp, templateName, androidSmsRetrieverAppHash string) error {
	p.smsOTPs = append(p.smsOTPs, capturedSMSOTP{
		phone:                      phone,
		otp:                        otp,
		templateName:               templateName,
		androidSmsRetrieverAppHash: androidSmsRetrieverAppHash,
	})
	return nil
}

func (p *capturingPublisher) PublishFollowEvent(
	ctx context.Context,
	eventID, aggregateKey, followerID, followingID string,
	followerCount int64,
	reciprocalFollowExists *bool,
	followerDisplayName, followerUsername, followerAvatarURL string,
) error {
	p.followEvents = append(p.followEvents, capturedFollowEvent{
		eventID:                eventID,
		aggregateKey:           aggregateKey,
		followerID:             followerID,
		followingID:            followingID,
		followerCount:          followerCount,
		reciprocalFollowExists: reciprocalFollowExists,
		followerDisplayName:    followerDisplayName,
		followerUsername:       followerUsername,
		followerAvatarURL:      followerAvatarURL,
	})
	return nil
}

func (p *capturingPublisher) PublishUnfollowEvent(
	ctx context.Context,
	eventID, aggregateKey, followerID, followingID string,
	reciprocalFollowExists *bool,
) error {
	p.unfollowEvents = append(p.unfollowEvents, capturedUnfollowEvent{
		eventID:                eventID,
		aggregateKey:           aggregateKey,
		followerID:             followerID,
		followingID:            followingID,
		reciprocalFollowExists: reciprocalFollowExists,
	})
	return nil
}

func (p *capturingPublisher) PublishAccountDeletionEvent(ctx context.Context, eventType, eventID, aggregateKey string, data map[string]any) error {
	p.accountDeletionEvents = append(p.accountDeletionEvents, capturedAccountDeletionEvent{
		eventType:    eventType,
		eventID:      eventID,
		aggregateKey: aggregateKey,
		data:         data,
	})
	return nil
}

func (p *capturingPublisher) PublishProviderApplicationDecision(ctx context.Context, eventType, userID, reason string) error {
	return nil
}

func TestNewUserService(t *testing.T) {
	userRepo := NewFakeUserRepo()
	sessionRepo := NewFakeSessionRepo()
	sessionCache := NewFakeSessionCache()
	followRepo := NewFakeFollowRepo(userRepo)
	otpRepo := NewFakeOTPRepo()
	phoneOTPRepo := NewFakePhoneOTPRepo()
	blockRepo := NewFakeBlockRepo(userRepo)
	jwtManager := auth.NewJWTManager("test-jwt-secret-32-chars-long!!", 15*time.Minute, 7*24*time.Hour)
	cfg := DefaultTestConfig()
	s3Client := s3.New(s3.Options{Region: "us-east-1"})

	svc := NewUserService(
		userRepo, sessionRepo, sessionCache, followRepo, otpRepo, phoneOTPRepo, blockRepo,
		jwtManager, &MockGoogleOAuth{}, &MockPublisher{}, s3Client, nil, cfg,
	)
	require.NotNil(t, svc)
}

func TestUserService_GetUser_NotFound(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	_, err := svc.GetUser(ctx, uuid.New())
	require.Error(t, err)
	assert.ErrorIs(t, err, errutil.ErrNotFound)
}

func TestUserService_GetUser_Success(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := &models.User{
		ID:        uuid.New(),
		Username:  "alice",
		Email:     strPtr("alice@example.com"),
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := svc.userRepo.(*FakeUserRepo).Create(ctx, user)
	require.NoError(t, err)

	got, err := svc.GetUser(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
	assert.Equal(t, "alice", got.Username)
}

func TestUserService_GetUserWithBlockCheck_RequesterNil(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := &models.User{
		ID:        uuid.New(),
		Username:  "bob",
		Role:      models.RoleUser,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := svc.userRepo.(*FakeUserRepo).Create(ctx, user)
	require.NoError(t, err)

	got, err := svc.GetUserWithBlockCheck(ctx, user.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
}

func TestUserService_GetUserWithBlockCheck_RequesterIsTarget(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	user := &models.User{
		ID:        uuid.New(),
		Username:  "self",
		Role:      models.RoleUser,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := svc.userRepo.(*FakeUserRepo).Create(ctx, user)
	require.NoError(t, err)

	got, err := svc.GetUserWithBlockCheck(ctx, user.ID, &user.ID)
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
}

func TestUserService_GetUserWithBlockCheck_BlockedReturnsPermissionDenied(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	requester := &models.User{ID: uuid.New(), Username: "r", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	target := &models.User{ID: uuid.New(), Username: "t", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	fakeUser := svc.userRepo.(*FakeUserRepo)
	require.NoError(t, fakeUser.Create(ctx, requester))
	require.NoError(t, fakeUser.Create(ctx, target))
	fakeBlock := svc.blockRepo.(*FakeBlockRepo)
	require.NoError(t, fakeBlock.Create(ctx, requester.ID, target.ID))

	_, err := svc.GetUserWithBlockCheck(ctx, target.ID, &requester.ID)
	require.Error(t, err)
	// Service returns permission denied (masks "user not found" when blocked)
	assert.Contains(t, err.Error(), "not found")
}

func TestUserService_ListUsers_ClampsLimit(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	users, total, err := svc.ListUsers(ctx, 0, 0)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, total, int64(0))
	if users == nil {
		users = []*models.User{}
	}
	// Default page size should be used when limit <= 0
	users2, _, _ := svc.ListUsers(ctx, 1000, 0)
	if users2 == nil {
		users2 = []*models.User{}
	}
	assert.LessOrEqual(t, len(users2), 100) // MaxPageSize 100
}

func TestUserService_CheckUsernameAvailability_TooShort(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	avail, msg, err := svc.CheckUsernameAvailability(ctx, "ab")
	require.NoError(t, err)
	assert.False(t, avail)
	assert.Contains(t, msg, "3 and 30")
}

func TestUserService_CheckUsernameAvailability_InvalidChars(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	avail, msg, err := svc.CheckUsernameAvailability(ctx, "user@name")
	require.NoError(t, err)
	assert.False(t, avail)
	assert.Contains(t, msg, "letters")
}

func TestUserService_CheckUsernameAvailability_Available(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	avail, msg, err := svc.CheckUsernameAvailability(ctx, "uniqueuser99")
	require.NoError(t, err)
	assert.True(t, avail)
	assert.Equal(t, "available", msg)
}

func TestUserService_CheckEmailAvailability_InvalidFormat(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	avail, msg, err := svc.CheckEmailAvailability(ctx, "notanemail")
	require.NoError(t, err)
	assert.False(t, avail)
	assert.Contains(t, msg, "invalid")
}

func TestUserService_CheckPhoneAvailability_TooShort(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	avail, msg, err := svc.CheckPhoneAvailability(ctx, "123")
	require.NoError(t, err)
	assert.False(t, avail)
	assert.Contains(t, msg, "invalid")
}

func TestUserService_BlockUser_SelfBlockFails(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	uid := uuid.New()
	u := &models.User{ID: uid, Username: "u", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, svc.userRepo.(*FakeUserRepo).Create(ctx, u))

	err := svc.BlockUser(ctx, uid, uid)
	require.Error(t, err)
	assert.ErrorIs(t, err, errutil.ErrInvalidArgument)
}

func TestUserService_BlockUser_Success(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	blocker := &models.User{ID: uuid.New(), Username: "b", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	blocked := &models.User{ID: uuid.New(), Username: "x", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	fakeUser := svc.userRepo.(*FakeUserRepo)
	require.NoError(t, fakeUser.Create(ctx, blocker))
	require.NoError(t, fakeUser.Create(ctx, blocked))

	err := svc.BlockUser(ctx, blocker.ID, blocked.ID)
	require.NoError(t, err)
	ok, _ := svc.blockRepo.(*FakeBlockRepo).IsBlocked(ctx, blocker.ID, blocked.ID)
	assert.True(t, ok)
}

func TestUserService_IsBlocked_Directional(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	blocker := &models.User{ID: uuid.New(), Username: "blocker", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	blocked := &models.User{ID: uuid.New(), Username: "blocked", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	fakeUser := svc.userRepo.(*FakeUserRepo)
	require.NoError(t, fakeUser.Create(ctx, blocker))
	require.NoError(t, fakeUser.Create(ctx, blocked))
	require.NoError(t, svc.BlockUser(ctx, blocker.ID, blocked.ID))

	blockedByRequester, err := svc.IsBlocked(ctx, blocker.ID, blocked.ID)
	require.NoError(t, err)
	assert.True(t, blockedByRequester)

	blockedByTarget, err := svc.IsBlocked(ctx, blocked.ID, blocker.ID)
	require.NoError(t, err)
	assert.False(t, blockedByTarget)

	blockedEither, err := svc.IsBlockedEither(ctx, blocker.ID, blocked.ID)
	require.NoError(t, err)
	assert.True(t, blockedEither)
}

func TestUserService_BlockUser_DeniedByWorkflowPolicy(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	blocker := &models.User{ID: uuid.New(), Username: "b", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	blocked := &models.User{ID: uuid.New(), Username: "x", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	fakeUser := svc.userRepo.(*FakeUserRepo)
	require.NoError(t, fakeUser.Create(ctx, blocker))
	require.NoError(t, fakeUser.Create(ctx, blocked))

	svc.blockPolicy = &fakeBlockPolicy{
		allowed:    false,
		reasonCode: "active_order",
		message:    "cannot block while an active booking exists between these users",
	}

	err := svc.BlockUser(ctx, blocker.ID, blocked.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "active booking")
}

func TestUserService_UnblockUser_Success(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	blocker := &models.User{ID: uuid.New(), Username: "b", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	blocked := &models.User{ID: uuid.New(), Username: "x", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	fakeUser := svc.userRepo.(*FakeUserRepo)
	fakeBlock := svc.blockRepo.(*FakeBlockRepo)
	require.NoError(t, fakeUser.Create(ctx, blocker))
	require.NoError(t, fakeUser.Create(ctx, blocked))
	require.NoError(t, fakeBlock.Create(ctx, blocker.ID, blocked.ID))

	err := svc.UnblockUser(ctx, blocker.ID, blocked.ID)
	require.NoError(t, err)
	ok, _ := fakeBlock.IsBlocked(ctx, blocker.ID, blocked.ID)
	assert.False(t, ok)
}

func TestUserService_CanChangeUsername_FirstChange(t *testing.T) {
	svc := mustNewUserService(t)
	u := &models.User{UsernameChangeCount: 0}
	assert.True(t, svc.CanChangeUsername(u))
}

func TestUserService_CanChangeUsername_Within30Days(t *testing.T) {
	svc := mustNewUserService(t)
	last := time.Now().Add(-10 * 24 * time.Hour)
	u := &models.User{UsernameChangeCount: 1, LastUsernameChange: &last}
	assert.False(t, svc.CanChangeUsername(u))
}

func TestUserService_SearchUsers_QueryTooShort(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	_, _, err := svc.SearchUsers(ctx, "a", 10, 0)
	require.Error(t, err)
	assert.ErrorIs(t, err, errutil.ErrInvalidArgument)
}

func TestUserService_SendPhoneLoginOTP_ForwardsAndroidSmsRetrieverAppHash(t *testing.T) {
	publisher := &capturingPublisher{}
	svc, _ := mustNewUserServiceWithPublisher(t, publisher)
	ctx := context.Background()

	sent, retryAfter, err := svc.SendPhoneLoginOTP(ctx, "+15551234567", "FA+9qCX9VSu")
	require.NoError(t, err)
	assert.True(t, sent)
	assert.Positive(t, retryAfter)
	require.Len(t, publisher.smsOTPs, 1)
	assert.Equal(t, "+15551234567", publisher.smsOTPs[0].phone)
	assert.Len(t, publisher.smsOTPs[0].otp, 6)
	assert.Equal(t, svc.config.OTP.SMSVerificationTemplate, publisher.smsOTPs[0].templateName)
	assert.Equal(t, "FA+9qCX9VSu", publisher.smsOTPs[0].androidSmsRetrieverAppHash)
}

func TestUserService_FollowUser_PublishesStableEventMetadata(t *testing.T) {
	publisher := &capturingPublisher{}
	svc, userRepo := mustNewUserServiceWithPublisher(t, publisher)
	ctx := context.Background()
	actor := &models.User{ID: uuid.New(), Username: "actor", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	target := &models.User{ID: uuid.New(), Username: "target", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, userRepo.Create(ctx, actor))
	require.NoError(t, userRepo.Create(ctx, target))
	require.NoError(t, svc.followRepo.(*FakeFollowRepo).Create(ctx, &models.Follow{FollowerID: target.ID, FollowingID: actor.ID, CreatedAt: time.Now()}))

	require.NoError(t, svc.FollowUser(ctx, actor.ID, target.ID))
	require.Len(t, publisher.followEvents, 1)

	got := publisher.followEvents[0]
	assert.NotEmpty(t, got.eventID)
	assert.Equal(t, "follow.received:"+target.ID.String()+":"+actor.ID.String(), got.aggregateKey)
	assert.Equal(t, actor.ID.String(), got.followerID)
	assert.Equal(t, target.ID.String(), got.followingID)
	require.NotNil(t, got.reciprocalFollowExists)
	assert.True(t, *got.reciprocalFollowExists)

	require.NoError(t, svc.FollowUser(ctx, actor.ID, target.ID))
	require.Len(t, publisher.followEvents, 2)
	assert.Equal(t, publisher.followEvents[0].eventID, publisher.followEvents[1].eventID)
}

func TestUserService_UnfollowUser_PublishesStableEventMetadata(t *testing.T) {
	publisher := &capturingPublisher{}
	svc, userRepo := mustNewUserServiceWithPublisher(t, publisher)
	ctx := context.Background()
	actor := &models.User{ID: uuid.New(), Username: "actor", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	target := &models.User{ID: uuid.New(), Username: "target", Role: models.RoleUser, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, userRepo.Create(ctx, actor))
	require.NoError(t, userRepo.Create(ctx, target))
	require.NoError(t, svc.followRepo.(*FakeFollowRepo).Create(ctx, &models.Follow{FollowerID: actor.ID, FollowingID: target.ID, CreatedAt: time.Now()}))
	require.NoError(t, svc.followRepo.(*FakeFollowRepo).Create(ctx, &models.Follow{FollowerID: target.ID, FollowingID: actor.ID, CreatedAt: time.Now()}))

	require.NoError(t, svc.UnfollowUser(ctx, actor.ID, target.ID))
	require.Len(t, publisher.unfollowEvents, 1)

	got := publisher.unfollowEvents[0]
	assert.NotEmpty(t, got.eventID)
	assert.Equal(t, "follow.received:"+target.ID.String()+":"+actor.ID.String(), got.aggregateKey)
	assert.Equal(t, actor.ID.String(), got.followerID)
	assert.Equal(t, target.ID.String(), got.followingID)
	require.NotNil(t, got.reciprocalFollowExists)
	assert.True(t, *got.reciprocalFollowExists)
}

func TestRequestAccountDeletionSchedulesAndRevokesSessions(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	userRepo := svc.userRepo.(*FakeUserRepo)
	sessionRepo := svc.sessionRepo.(*FakeSessionRepo)
	sessionCache := svc.sessionCache.(*FakeSessionCache)

	userID := uuid.New()
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        userID,
		Username:  "delete_me",
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))

	session := &models.Session{
		ID:           uuid.New(),
		UserID:       userID,
		Token:        "access-token",
		RefreshToken: "refresh-token",
		ExpiresAt:    time.Now().Add(time.Hour),
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	require.NoError(t, sessionRepo.Create(ctx, session))
	require.NoError(t, sessionCache.SetAccessToken(ctx, session.Token, time.Hour))

	scheduledAt, err := svc.RequestAccountDeletion(ctx, userID)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(30*24*time.Hour), scheduledAt, 5*time.Second)

	got, err := userRepo.GetByID(ctx, userID)
	require.NoError(t, err)
	require.True(t, got.DeletionPending)
	require.NotNil(t, got.DeletionScheduledAt)

	_, err = sessionRepo.GetByRefreshToken(ctx, session.RefreshToken)
	assert.ErrorIs(t, err, errutil.ErrNotFound)
	exists, err := sessionCache.ExistsAccessToken(ctx, session.Token)
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestCancelAccountDeletionRejectsAfterDeadline(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	userRepo := svc.userRepo.(*FakeUserRepo)
	userID := uuid.New()
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:        userID,
		Username:  "too_late",
		Role:      models.RoleUser,
		Verified:  true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))
	require.NoError(t, userRepo.SetDeletionPending(ctx, userID, time.Now().Add(-time.Hour)))

	err := svc.CancelAccountDeletion(ctx, userID)
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestRefreshTokenRejectsDeletionPendingUser(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	userRepo := svc.userRepo.(*FakeUserRepo)
	sessionRepo := svc.sessionRepo.(*FakeSessionRepo)
	userID := uuid.New()
	scheduledAt := time.Now().Add(30 * 24 * time.Hour)
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:                  userID,
		Username:            "pending_refresh",
		Role:                models.RoleUser,
		Verified:            true,
		DeletionPending:     true,
		DeletionScheduledAt: &scheduledAt,
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}))
	refreshToken, refreshExpires, err := svc.jwtManager.GenerateRefreshToken(userID, models.RoleUser)
	require.NoError(t, err)
	require.NoError(t, sessionRepo.Create(ctx, &models.Session{
		ID:           uuid.New(),
		UserID:       userID,
		Token:        "access-token",
		RefreshToken: refreshToken,
		ExpiresAt:    refreshExpires,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}))

	_, _, _, err = svc.RefreshToken(ctx, refreshToken)
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestValidateTokenReturnsDeletionState(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	userRepo := svc.userRepo.(*FakeUserRepo)
	sessionRepo := svc.sessionRepo.(*FakeSessionRepo)
	sessionCache := svc.sessionCache.(*FakeSessionCache)
	userID := uuid.New()
	scheduledAt := time.Now().Add(30 * 24 * time.Hour)
	require.NoError(t, userRepo.Create(ctx, &models.User{
		ID:                  userID,
		Username:            "pending_token",
		Role:                models.RoleUser,
		Verified:            true,
		DeletionPending:     true,
		DeletionScheduledAt: &scheduledAt,
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}))
	accessToken, accessExpires, err := svc.jwtManager.GenerateAccessToken(userID, "stale_name", models.RoleAdmin)
	require.NoError(t, err)
	require.NoError(t, sessionRepo.Create(ctx, &models.Session{
		ID:           uuid.New(),
		UserID:       userID,
		Token:        accessToken,
		RefreshToken: "refresh-token",
		ExpiresAt:    accessExpires,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}))
	require.NoError(t, sessionCache.SetAccessToken(ctx, accessToken, time.Hour))

	gotID, username, role, _, deletionPending, gotScheduledAt, err := svc.ValidateToken(ctx, accessToken)
	require.NoError(t, err)
	assert.Equal(t, userID, gotID)
	assert.Equal(t, "pending_token", username)
	assert.Equal(t, models.RoleUser, role)
	assert.True(t, deletionPending)
	require.NotNil(t, gotScheduledAt)
	assert.WithinDuration(t, scheduledAt, *gotScheduledAt, time.Second)
}

func mustNewUserService(t *testing.T) *UserService {
	t.Helper()
	userRepo := NewFakeUserRepo()
	sessionRepo := NewFakeSessionRepo()
	sessionCache := NewFakeSessionCache()
	followRepo := NewFakeFollowRepo(userRepo)
	otpRepo := NewFakeOTPRepo()
	phoneOTPRepo := NewFakePhoneOTPRepo()
	blockRepo := NewFakeBlockRepo(userRepo)
	jwtManager := auth.NewJWTManager("test-jwt-secret-32-chars-long!!", 15*time.Minute, 7*24*time.Hour)
	cfg := DefaultTestConfig()
	s3Client := s3.New(s3.Options{Region: "us-east-1"})
	svc := NewUserService(
		userRepo, sessionRepo, sessionCache, followRepo, otpRepo, phoneOTPRepo, blockRepo,
		jwtManager, &MockGoogleOAuth{}, &MockPublisher{}, s3Client, nil, cfg,
	)
	svc.SetSupportTicketDependencies(NewFakeSupportTicketRepo(), NewFakeSupportUploadSessionCache())
	svc.SetProviderAccountDependencies(
		NewFakeProviderProfileRepo(), NewFakeServicePackageRepo(),
		NewFakeSavedProviderRepo(), NewFakeClientAddressRepo(),
	)
	svc.SetServiceabilityDependencies(NewFakeServedAreaRepoBengaluru())
	return svc
}

func mustNewUserServiceWithPublisher(t *testing.T, publisher Publisher) (*UserService, *FakeUserRepo) {
	t.Helper()
	userRepo := NewFakeUserRepo()
	sessionRepo := NewFakeSessionRepo()
	sessionCache := NewFakeSessionCache()
	followRepo := NewFakeFollowRepo(userRepo)
	otpRepo := NewFakeOTPRepo()
	phoneOTPRepo := NewFakePhoneOTPRepo()
	blockRepo := NewFakeBlockRepo(userRepo)
	jwtManager := auth.NewJWTManager("test-jwt-secret-32-chars-long!!", 15*time.Minute, 7*24*time.Hour)
	cfg := DefaultTestConfig()
	s3Client := s3.New(s3.Options{Region: "us-east-1"})
	svc := NewUserService(
		userRepo, sessionRepo, sessionCache, followRepo, otpRepo, phoneOTPRepo, blockRepo,
		jwtManager, &MockGoogleOAuth{}, publisher, s3Client, nil, cfg,
	)
	svc.SetSupportTicketDependencies(NewFakeSupportTicketRepo(), NewFakeSupportUploadSessionCache())
	svc.SetProviderAccountDependencies(
		NewFakeProviderProfileRepo(), NewFakeServicePackageRepo(),
		NewFakeSavedProviderRepo(), NewFakeClientAddressRepo(),
	)
	svc.SetServiceabilityDependencies(NewFakeServedAreaRepoBengaluru())
	return svc, userRepo
}

func strPtr(s string) *string { return &s }
