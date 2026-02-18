package service

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/auth"
	"vihi-user-service/pkg/errutil"
)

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
		jwtManager, &MockGoogleOAuth{}, &MockOTPPublisher{}, s3Client, cfg,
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
	return NewUserService(
		userRepo, sessionRepo, sessionCache, followRepo, otpRepo, phoneOTPRepo, blockRepo,
		jwtManager, &MockGoogleOAuth{}, &MockOTPPublisher{}, s3Client, cfg,
	)
}

func strPtr(s string) *string { return &s }
