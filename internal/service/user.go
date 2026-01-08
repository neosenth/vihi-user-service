package service

import (
	"context"
	"strings"
	"time"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
	"vihi-user-service/pkg/auth"
	"vihi-user-service/pkg/errutil"
	"vihi-user-service/pkg/google"
	kafkapkg "vihi-user-service/pkg/kafka"
	"vihi-user-service/pkg/otp"
	"vihi-user-service/pkg/password"
	"vihi-user-service/pkg/username"

	"github.com/google/uuid"
)

type UserService struct {
	userRepo       repository.UserRepository
	sessionRepo    repository.SessionRepository
	followRepo     repository.FollowRepository
	otpRepo        repository.OTPRepository
	phoneOTPRepo   repository.PhoneOTPRepository
	jwtManager     *auth.JWTManager
	googleOAuth    *google.GoogleOAuth
	kafkaPublisher *kafkapkg.OTPPublisher
	config         *config.Config
}

func NewUserService(
	userRepo repository.UserRepository,
	sessionRepo repository.SessionRepository,
	followRepo repository.FollowRepository,
	otpRepo repository.OTPRepository,
	phoneOTPRepo repository.PhoneOTPRepository,
	jwtManager *auth.JWTManager,
	googleOAuth *google.GoogleOAuth,
	kafkaPublisher *kafkapkg.OTPPublisher,
	cfg *config.Config,
) *UserService {
	return &UserService{
		userRepo:       userRepo,
		sessionRepo:    sessionRepo,
		followRepo:     followRepo,
		otpRepo:        otpRepo,
		phoneOTPRepo:   phoneOTPRepo,
		jwtManager:     jwtManager,
		googleOAuth:    googleOAuth,
		kafkaPublisher: kafkaPublisher,
		config:         cfg,
	}
}

// User CRUD operations

func (s *UserService) CreateUser(ctx context.Context, username, email, pwd, phone string) (*models.User, error) {
	// Check if user exists
	_, err := s.userRepo.GetByEmail(ctx, email)
	if err == nil {
		return nil, errutil.ErrAlreadyExists
	}
	if err != errutil.ErrNotFound {
		return nil, err
	}

	_, err = s.userRepo.GetByUsername(ctx, username)
	if err == nil {
		return nil, errutil.ErrAlreadyExists
	}
	if err != errutil.ErrNotFound {
		return nil, err
	}

	// Hash password
	passwordHash, err := password.Hash(pwd)
	if err != nil {
		return nil, err
	}

	// Create user
	emailPtr := &email
	passwordHashPtr := &passwordHash
	phonePtr := &phone
	user := &models.User{
		ID:           uuid.New(),
		Username:     username,
		Email:        emailPtr,
		Phone:        phonePtr,
		PasswordHash: passwordHashPtr,
		AuthProvider: "local",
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

	if user.PasswordHash == nil || !password.Verify(pwd, *user.PasswordHash) {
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

func (s *UserService) ValidateToken(ctx context.Context, token string) (uuid.UUID, string, time.Time, error) {
	claims, err := s.jwtManager.ValidateToken(token)
	if err != nil {
		return uuid.Nil, "", time.Time{}, errutil.ErrUnauthenticated
	}

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		return uuid.Nil, "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Check session exists
	_, err = s.sessionRepo.GetByToken(ctx, token)
	if err != nil {
		return uuid.Nil, "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Get user to retrieve username
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return uuid.Nil, "", time.Time{}, errutil.ErrUnauthenticated
	}

	expiresAt := time.Time{}
	if claims.ExpiresAt != nil {
		expiresAt = claims.ExpiresAt.Time
	}

	return userID, user.Username, expiresAt, nil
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

// Phone OTP Authentication

// SendPhoneLoginOTP sends an OTP to the phone number for login/registration
// Returns (sent bool, retryAfterSeconds int64, error)
// - sent=true: OTP was sent, retryAfterSeconds is the cooldown before next request
// - sent=false: OTP was NOT sent due to rate limit/cooldown, retryAfterSeconds is wait time
//
// Logic:
// - If an unexpired, unverified OTP exists → resend same OTP (with cooldown between resends)
// - Only generate new OTP if the existing one is expired or was successfully verified
func (s *UserService) SendPhoneLoginOTP(ctx context.Context, phone string) (bool, int64, error) {
	// Validate phone format (E.164)
	phone = strings.TrimSpace(phone)
	if !strings.HasPrefix(phone, "+") {
		return false, 0, errutil.NewInvalidArgumentError(ctx, "phone must be in E.164 format", map[string]string{"phone": "must start with +"})
	}

	// Check rate limits - get recent OTPs in last 10 minutes
	recentOTPs, err := s.phoneOTPRepo.GetRecentByPhone(ctx, phone, 10*time.Minute)
	if err != nil && err != errutil.ErrNotFound {
		return false, 0, err
	}

	// Rate limit: max 3 OTPs per 10 minutes (only counts NEW OTPs, not resends)
	// This is checked later when generating new OTP

	// Check if there's an existing valid OTP (unexpired and unverified)
	// If so, resend the same OTP instead of generating a new one
	if len(recentOTPs) > 0 {
		lastOTP := recentOTPs[0] // Most recent OTP

		// If OTP is not expired AND not already verified, resend same OTP
		if lastOTP.ExpiresAt.After(time.Now()) && lastOTP.VerifiedAt == nil {
			// Use LastSentAt for cooldown check (not CreatedAt)
			timeSinceLastSent := time.Since(lastOTP.LastSentAt)

			// Check cooldown - must wait between resends
			if timeSinceLastSent < s.config.OTPCooldown {
				retryAfter := int64(s.config.OTPCooldown.Seconds() - timeSinceLastSent.Seconds())
				if retryAfter < 1 {
					retryAfter = 1
				}
				// OTP NOT sent - cooldown active, must wait
				return false, retryAfter, nil
			}

			// Cooldown passed - resend the same OTP
			if err := s.kafkaPublisher.PublishSMSOTP(ctx, phone, lastOTP.Code); err != nil {
				return false, 0, err
			}

			// Update last_sent_at timestamp
			if err := s.phoneOTPRepo.UpdateLastSentAt(ctx, lastOTP.ID); err != nil {
				// Log but don't fail - OTP was already sent
				// In production, you might want to handle this differently
			}

			// OTP resent successfully, return cooldown period
			return true, int64(s.config.OTPCooldown.Seconds()), nil
		}
	}

	// No valid OTP exists (expired or verified) - generate a new one
	// First check rate limit for NEW OTP generation
	if len(recentOTPs) >= 3 {
		// Calculate retry after seconds based on oldest OTP in the window
		oldestOTP := recentOTPs[len(recentOTPs)-1]
		retryAfter := int64(10*60 - time.Since(oldestOTP.CreatedAt).Seconds())
		if retryAfter < 0 {
			retryAfter = 0
		}
		// OTP NOT sent - rate limited
		return false, retryAfter, nil
	}

	// Generate new OTP
	code, err := otp.GenerateNumericOTP(6)
	if err != nil {
		return false, 0, err
	}

	// Create phone login OTP
	now := time.Now()
	otpModel := &models.PhoneLoginOTP{
		ID:         uuid.New(),
		Phone:      phone,
		Code:       code,
		Attempts:   0,
		ExpiresAt:  now.Add(s.config.OTPExpiry),
		LastSentAt: now,
		CreatedAt:  now,
	}

	if err := s.phoneOTPRepo.Create(ctx, otpModel); err != nil {
		return false, 0, err
	}

	// Publish to Kafka
	if err := s.kafkaPublisher.PublishSMSOTP(ctx, phone, code); err != nil {
		return false, 0, err
	}

	// Success: new OTP sent, return cooldown period
	return true, int64(s.config.OTPCooldown.Seconds()), nil
}

// VerifyPhoneLoginOTP verifies the OTP and logs in or creates a new user
func (s *UserService) VerifyPhoneLoginOTP(ctx context.Context, phone, code, deviceID, deviceName string) (*models.User, string, string, time.Time, bool, error) {
	phone = strings.TrimSpace(phone)

	// Get OTP
	otpModel, err := s.phoneOTPRepo.GetByPhoneAndCode(ctx, phone, code)
	if err != nil {
		return nil, "", "", time.Time{}, false, errutil.ErrUnauthenticated
	}

	// Check if already verified
	if otpModel.VerifiedAt != nil {
		return nil, "", "", time.Time{}, false, errutil.NewInvalidArgumentError(ctx, "OTP already used", nil)
	}

	// Check attempts (max 5)
	if otpModel.Attempts >= 5 {
		return nil, "", "", time.Time{}, false, errutil.NewInvalidArgumentError(ctx, "too many attempts", nil)
	}

	// Increment attempts
	if err := s.phoneOTPRepo.IncrementAttempts(ctx, otpModel.ID); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Verify OTP
	if err := s.phoneOTPRepo.Verify(ctx, otpModel.ID); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Check if user exists
	user, err := s.userRepo.GetByPhone(ctx, phone)
	isNewUser := false
	if err == errutil.ErrNotFound {
		// Create new user with auto-generated username
		username, err := s.generateUniqueUsername(ctx)
		if err != nil {
			return nil, "", "", time.Time{}, false, err
		}

		phonePtr := &phone
		user = &models.User{
			ID:            uuid.New(),
			Username:      username,
			Phone:         phonePtr,
			PhoneVerified: true,
			AuthProvider:  "phone",
			CreatedAt:     time.Now(),
			UpdatedAt:     time.Now(),
		}

		if err := s.userRepo.Create(ctx, user); err != nil {
			return nil, "", "", time.Time{}, false, err
		}
		isNewUser = true
	} else if err != nil {
		return nil, "", "", time.Time{}, false, err
	} else {
		// Update phone verified status if not already verified
		if !user.PhoneVerified {
			user.PhoneVerified = true
			if err := s.userRepo.Update(ctx, user); err != nil {
				return nil, "", "", time.Time{}, false, err
			}
		}
	}

	// Generate tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Manage session limits
	if err := s.enforceSessionLimits(ctx, user.ID); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Create session
	deviceIDPtr := &deviceID
	deviceNamePtr := &deviceName
	session := &models.Session{
		ID:           uuid.New(),
		UserID:       user.ID,
		Token:        accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    refreshExpires,
		DeviceID:     deviceIDPtr,
		DeviceName:   deviceNamePtr,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := s.sessionRepo.Create(ctx, session); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	return user, accessToken, refreshToken, accessExpires, isNewUser, nil
}

// generateUniqueUsername generates a unique username
func (s *UserService) generateUniqueUsername(ctx context.Context) (string, error) {
	maxAttempts := 10
	for i := 0; i < maxAttempts; i++ {
		username, err := username.GenerateRandomUsername()
		if err != nil {
			return "", err
		}

		_, err = s.userRepo.GetByUsername(ctx, username)
		if err == errutil.ErrNotFound {
			return username, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errutil.NewInternalError(ctx, "failed to generate unique username")
}

// enforceSessionLimits enforces the maximum number of sessions per user
func (s *UserService) enforceSessionLimits(ctx context.Context, userID uuid.UUID) error {
	count, err := s.sessionRepo.CountByUserID(ctx, userID)
	if err != nil {
		return err
	}

	if count >= s.config.MaxSessionsPerUser {
		// Delete oldest sessions, keeping max-1
		if err := s.sessionRepo.DeleteOldestByUserID(ctx, userID, s.config.MaxSessionsPerUser-1); err != nil {
			return err
		}
	}
	return nil
}

// Google OAuth

// GoogleAuth authenticates a user with Google ID token (mobile flow)
func (s *UserService) GoogleAuth(ctx context.Context, idToken, deviceID, deviceName string) (*models.User, string, string, time.Time, bool, error) {
	// Verify ID token
	claims, err := s.googleOAuth.VerifyIDToken(ctx, idToken)
	if err != nil {
		return nil, "", "", time.Time{}, false, errutil.ErrUnauthenticated
	}

	// Check if user exists by Google ID
	user, err := s.userRepo.GetByGoogleID(ctx, claims.Sub)
	isNewUser := false
	if err == errutil.ErrNotFound {
		// Check if email exists (account linking)
		if claims.Email != "" {
			existingUser, err := s.userRepo.GetByEmail(ctx, claims.Email)
			if err == nil {
				// Link Google account to existing user
				existingUser.GoogleID = &claims.Sub
				if existingUser.AuthProvider == "local" {
					// Keep local as primary, but add Google
				} else {
					existingUser.AuthProvider = "google"
				}
				if err := s.userRepo.Update(ctx, existingUser); err != nil {
					return nil, "", "", time.Time{}, false, err
				}
				user = existingUser
			} else if err != errutil.ErrNotFound {
				return nil, "", "", time.Time{}, false, err
			}
		}

		// Create new user if still not found
		if user == nil {
			username, err := s.generateUniqueUsername(ctx)
			if err != nil {
				return nil, "", "", time.Time{}, false, err
			}

			emailPtr := &claims.Email
			googleIDPtr := &claims.Sub
			user = &models.User{
				ID:            uuid.New(),
				Username:      username,
				Email:         emailPtr,
				EmailVerified: claims.EmailVerified,
				GoogleID:      googleIDPtr,
				AuthProvider:  "google",
				CreatedAt:     time.Now(),
				UpdatedAt:     time.Now(),
			}

			if err := s.userRepo.Create(ctx, user); err != nil {
				return nil, "", "", time.Time{}, false, err
			}
			isNewUser = true
		}
	} else if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Generate tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Manage session limits
	if err := s.enforceSessionLimits(ctx, user.ID); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Create session
	deviceIDPtr := &deviceID
	deviceNamePtr := &deviceName
	session := &models.Session{
		ID:           uuid.New(),
		UserID:       user.ID,
		Token:        accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    refreshExpires,
		DeviceID:     deviceIDPtr,
		DeviceName:   deviceNamePtr,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := s.sessionRepo.Create(ctx, session); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	return user, accessToken, refreshToken, accessExpires, isNewUser, nil
}

// GetGoogleAuthURL generates a Google OAuth authorization URL
func (s *UserService) GetGoogleAuthURL(redirectURI, state string) string {
	return s.googleOAuth.GetAuthURL(redirectURI, state)
}

// GoogleAuthCallback handles the Google OAuth callback for web flow
// It exchanges the authorization code for tokens, verifies the ID token, and logs in or registers the user
func (s *UserService) GoogleAuthCallback(ctx context.Context, code, redirectURI, deviceID, deviceName string) (*models.User, string, string, time.Time, bool, error) {
	// Exchange auth code for tokens and verify ID token
	claims, err := s.googleOAuth.ExchangeCodeAndVerify(ctx, code, redirectURI)
	if err != nil {
		return nil, "", "", time.Time{}, false, errutil.NewInvalidArgumentError(ctx, "failed to verify Google authorization: "+err.Error(), nil)
	}

	// Check if user exists by Google ID
	user, err := s.userRepo.GetByGoogleID(ctx, claims.Sub)
	isNewUser := false

	if err == errutil.ErrNotFound {
		// User doesn't exist by Google ID, check by email
		if claims.Email != "" {
			existingUser, err := s.userRepo.GetByEmail(ctx, claims.Email)
			if err == nil {
				// User exists with this email but no Google ID linked - link it
				existingUser.GoogleID = &claims.Sub
				existingUser.EmailVerified = existingUser.EmailVerified || claims.EmailVerified
				if err := s.userRepo.Update(ctx, existingUser); err != nil {
					return nil, "", "", time.Time{}, false, err
				}
				user = existingUser
			} else if err != errutil.ErrNotFound {
				return nil, "", "", time.Time{}, false, err
			}
		}

		// Create new user if still not found
		if user == nil {
			username, err := s.generateUniqueUsername(ctx)
			if err != nil {
				return nil, "", "", time.Time{}, false, err
			}

			emailPtr := &claims.Email
			googleIDPtr := &claims.Sub
			user = &models.User{
				ID:            uuid.New(),
				Username:      username,
				Email:         emailPtr,
				EmailVerified: claims.EmailVerified,
				GoogleID:      googleIDPtr,
				AuthProvider:  "google",
				CreatedAt:     time.Now(),
				UpdatedAt:     time.Now(),
			}

			if err := s.userRepo.Create(ctx, user); err != nil {
				return nil, "", "", time.Time{}, false, err
			}
			isNewUser = true
		}
	} else if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Generate tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Manage session limits
	if err := s.enforceSessionLimits(ctx, user.ID); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// Create session
	deviceIDPtr := &deviceID
	deviceNamePtr := &deviceName
	session := &models.Session{
		ID:           uuid.New(),
		UserID:       user.ID,
		Token:        accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    refreshExpires,
		DeviceID:     deviceIDPtr,
		DeviceName:   deviceNamePtr,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := s.sessionRepo.Create(ctx, session); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	return user, accessToken, refreshToken, accessExpires, isNewUser, nil
}

// Username Management

// CanChangeUsername checks if user can change username
func (s *UserService) CanChangeUsername(user *models.User) bool {
	// First login: always allowed (username_change_count == 0)
	if user.UsernameChangeCount == 0 {
		return true
	}
	// After first change: once per 30 days
	if user.LastUsernameChange == nil {
		return true
	}
	return time.Since(*user.LastUsernameChange) >= 30*24*time.Hour
}

// UpdateUsername updates the username if allowed
func (s *UserService) UpdateUsername(ctx context.Context, userID uuid.UUID, newUsername string) (*models.User, time.Time, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, time.Time{}, err
	}

	// Check if can change
	if !s.CanChangeUsername(user) {
		nextChange := user.LastUsernameChange.Add(30 * 24 * time.Hour)
		return nil, nextChange, errutil.NewInvalidArgumentError(ctx, "username can only be changed once per 30 days", nil)
	}

	// Check if username is taken
	_, err = s.userRepo.GetByUsername(ctx, newUsername)
	if err == nil {
		return nil, time.Time{}, errutil.ErrAlreadyExists
	}
	if err != errutil.ErrNotFound {
		return nil, time.Time{}, err
	}

	// Update username
	now := time.Now()
	user.Username = newUsername
	user.LastUsernameChange = &now
	user.UsernameChangeCount++

	if err := s.userRepo.Update(ctx, user); err != nil {
		return nil, time.Time{}, err
	}

	nextChange := now.Add(30 * 24 * time.Hour)
	return user, nextChange, nil
}

// Session Management

// GetActiveSessions returns all active sessions for a user
func (s *UserService) GetActiveSessions(ctx context.Context, userID uuid.UUID) ([]*models.Session, error) {
	return s.sessionRepo.GetByUserID(ctx, userID)
}

// RevokeSession revokes a specific session
func (s *UserService) RevokeSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	sessions, err := s.sessionRepo.GetByUserID(ctx, userID)
	if err != nil {
		return err
	}

	// Verify session belongs to user
	found := false
	for _, sess := range sessions {
		if sess.ID == sessionID {
			found = true
			break
		}
	}
	if !found {
		return errutil.ErrNotFound
	}

	return s.sessionRepo.Delete(ctx, sessionID)
}

// Account Linking

// LinkGoogleAccount links a Google account to an existing user
func (s *UserService) LinkGoogleAccount(ctx context.Context, userID uuid.UUID, idToken string) (*models.User, error) {
	// Verify ID token
	claims, err := s.googleOAuth.VerifyIDToken(ctx, idToken)
	if err != nil {
		return nil, errutil.ErrUnauthenticated
	}

	// Get user
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Check if Google ID is already linked to another user
	existingUser, err := s.userRepo.GetByGoogleID(ctx, claims.Sub)
	if err == nil && existingUser.ID != userID {
		return nil, errutil.ErrAlreadyExists
	}
	if err != nil && err != errutil.ErrNotFound {
		return nil, err
	}

	// Link Google account
	googleIDPtr := &claims.Sub
	user.GoogleID = googleIDPtr
	if user.AuthProvider == "local" {
		// Keep local as primary
	} else {
		user.AuthProvider = "google"
	}

	return s.UpdateUser(ctx, user)
}

// LinkPhoneNumber links a phone number to an existing user
func (s *UserService) LinkPhoneNumber(ctx context.Context, userID uuid.UUID, phone, code string) (*models.User, error) {
	// Verify OTP
	verified, err := s.VerifyOTP(ctx, userID, code, "phone_verification")
	if err != nil || !verified {
		return nil, errutil.ErrUnauthenticated
	}

	// Get user
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Check if phone is already linked to another user
	existingUser, err := s.userRepo.GetByPhone(ctx, phone)
	if err == nil && existingUser.ID != userID {
		return nil, errutil.ErrAlreadyExists
	}
	if err != nil && err != errutil.ErrNotFound {
		return nil, err
	}

	// Link phone number
	phonePtr := &phone
	user.Phone = phonePtr
	user.PhoneVerified = true

	return s.UpdateUser(ctx, user)
}
