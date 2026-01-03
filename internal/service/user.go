package service

import (
	"context"
	"time"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
	"vihi-user-service/pkg/auth"
	"vihi-user-service/pkg/errutil"
	"vihi-user-service/pkg/otp"
	"vihi-user-service/pkg/password"

	"github.com/google/uuid"
)

type UserService struct {
	userRepo    repository.UserRepository
	sessionRepo repository.SessionRepository
	followRepo  repository.FollowRepository
	otpRepo     repository.OTPRepository
	jwtManager  *auth.JWTManager
	config      *config.Config
}

func NewUserService(
	userRepo repository.UserRepository,
	sessionRepo repository.SessionRepository,
	followRepo repository.FollowRepository,
	otpRepo repository.OTPRepository,
	jwtManager *auth.JWTManager,
	cfg *config.Config,
) *UserService {
	return &UserService{
		userRepo:    userRepo,
		sessionRepo: sessionRepo,
		followRepo:  followRepo,
		otpRepo:     otpRepo,
		jwtManager:  jwtManager,
		config:      cfg,
	}
}

// User CRUD operations

func (s *UserService) CreateUser(ctx context.Context, username, email, pwd, phone string) (*models.User, error) {
	// Check if user exists
	_, err := s.userRepo.GetByEmail(ctx, email)
	if err == nil {
		return nil, errutil.ErrAlreadyExists
	}
	if err != errutil.ErrNotFound && err != nil {
		return nil, err
	}

	_, err = s.userRepo.GetByUsername(ctx, username)
	if err == nil {
		return nil, errutil.ErrAlreadyExists
	}
	if err != errutil.ErrNotFound && err != nil {
		return nil, err
	}

	// Hash password
	passwordHash, err := password.Hash(pwd)
	if err != nil {
		return nil, err
	}

	// Create user
	user := &models.User{
		ID:           uuid.New(),
		Username:     username,
		Email:        email,
		Phone:        &phone,
		PasswordHash: passwordHash,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := s.userRepo.Create(ctx, user); err != nil {
		return nil, err
	}

	return user, nil
}

func (s *UserService) GetUser(ctx context.Context, id uuid.UUID) (*models.User, error) {
	return s.userRepo.GetByID(ctx, id)
}

func (s *UserService) UpdateUser(ctx context.Context, user *models.User) (*models.User, error) {
	if err := s.userRepo.Update(ctx, user); err != nil {
		return nil, err
	}
	return s.userRepo.GetByID(ctx, user.ID)
}

func (s *UserService) DeleteUser(ctx context.Context, id uuid.UUID) error {
	return s.userRepo.Delete(ctx, id)
}

func (s *UserService) ListUsers(ctx context.Context, limit, offset int) ([]*models.User, int64, error) {
	if limit <= 0 {
		limit = s.config.DefaultPageSize
	}
	if limit > s.config.MaxPageSize {
		limit = s.config.MaxPageSize
	}

	users, err := s.userRepo.List(ctx, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.userRepo.Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// Authentication

func (s *UserService) Authenticate(ctx context.Context, email, pwd string) (*models.User, string, string, time.Time, error) {
	user, err := s.userRepo.GetByEmail(ctx, email)
	if err != nil {
		return nil, "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	if !password.Verify(pwd, user.PasswordHash) {
		return nil, "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Generate tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, err
	}

	// Create session
	session := &models.Session{
		ID:           uuid.New(),
		UserID:       user.ID,
		Token:        accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    refreshExpires,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := s.sessionRepo.Create(ctx, session); err != nil {
		return nil, "", "", time.Time{}, err
	}

	return user, accessToken, refreshToken, accessExpires, nil
}

func (s *UserService) ValidateToken(ctx context.Context, token string) (uuid.UUID, time.Time, error) {
	claims, err := s.jwtManager.ValidateToken(token)
	if err != nil {
		return uuid.Nil, time.Time{}, errutil.ErrUnauthenticated
	}

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		return uuid.Nil, time.Time{}, errutil.ErrUnauthenticated
	}

	// Check session exists
	_, err = s.sessionRepo.GetByToken(ctx, token)
	if err != nil {
		return uuid.Nil, time.Time{}, errutil.ErrUnauthenticated
	}

	expiresAt := time.Time{}
	if claims.ExpiresAt != nil {
		expiresAt = claims.ExpiresAt.Time
	}

	return userID, expiresAt, nil
}

func (s *UserService) RefreshToken(ctx context.Context, refreshToken string) (string, string, time.Time, error) {
	claims, err := s.jwtManager.ValidateToken(refreshToken)
	if err != nil {
		return "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		return "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Check session exists
	session, err := s.sessionRepo.GetByRefreshToken(ctx, refreshToken)
	if err != nil {
		return "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Generate new tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(userID)
	if err != nil {
		return "", "", time.Time{}, err
	}

	newRefreshToken, _, err := s.jwtManager.GenerateRefreshToken(userID)
	if err != nil {
		return "", "", time.Time{}, err
	}

	// Update session
	session.Token = accessToken
	session.RefreshToken = newRefreshToken
	session.UpdatedAt = time.Now()

	if err := s.sessionRepo.Update(ctx, session); err != nil {
		return "", "", time.Time{}, err
	}

	return accessToken, newRefreshToken, accessExpires, nil
}

func (s *UserService) Logout(ctx context.Context, refreshToken string) error {
	return s.sessionRepo.DeleteByRefreshToken(ctx, refreshToken)
}

// OTP operations

func (s *UserService) SendOTP(ctx context.Context, userID uuid.UUID, otpType, channel string) (string, error) {
	// Generate OTP
	code, err := otp.GenerateNumericOTP(6)
	if err != nil {
		return "", err
	}

	otpModel := &models.OTP{
		ID:        uuid.New(),
		UserID:    userID,
		Code:      code,
		Type:      otpType,
		Channel:   channel,
		ExpiresAt: time.Now().Add(s.config.OTPExpiry),
		CreatedAt: time.Now(),
	}

	if err := s.otpRepo.Create(ctx, otpModel); err != nil {
		return "", err
	}

	return code, nil
}

func (s *UserService) VerifyOTP(ctx context.Context, userID uuid.UUID, code, otpType string) (bool, error) {
	otpModel, err := s.otpRepo.GetByCode(ctx, userID, code, otpType)
	if err != nil {
		return false, err
	}

	if otpModel.VerifiedAt != nil {
		return false, errutil.ErrInvalidArgument
	}

	if err := s.otpRepo.Verify(ctx, otpModel.ID); err != nil {
		return false, err
	}

	return true, nil
}

// Follow operations

func (s *UserService) FollowUser(ctx context.Context, followerID, followingID uuid.UUID) error {
	follow := &models.Follow{
		FollowerID:  followerID,
		FollowingID: followingID,
		CreatedAt:   time.Now(),
	}
	return s.followRepo.Create(ctx, follow)
}

func (s *UserService) UnfollowUser(ctx context.Context, followerID, followingID uuid.UUID) error {
	return s.followRepo.Delete(ctx, followerID, followingID)
}

func (s *UserService) GetFollowers(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, int64, error) {
	if limit <= 0 {
		limit = s.config.DefaultPageSize
	}
	if limit > s.config.MaxPageSize {
		limit = s.config.MaxPageSize
	}

	users, err := s.followRepo.GetFollowers(ctx, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.followRepo.CountFollowers(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

func (s *UserService) GetFollowing(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, int64, error) {
	if limit <= 0 {
		limit = s.config.DefaultPageSize
	}
	if limit > s.config.MaxPageSize {
		limit = s.config.MaxPageSize
	}

	users, err := s.followRepo.GetFollowing(ctx, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.followRepo.CountFollowing(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}
