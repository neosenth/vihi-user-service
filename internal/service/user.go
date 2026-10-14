package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	neturl "net/url"
	"path"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	"vihi-user-service/internal/config"
	localeutil "vihi-user-service/internal/locale"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
	"vihi-user-service/pkg/auth"
	"vihi-user-service/pkg/errutil"
	"vihi-user-service/pkg/google"
	"vihi-user-service/pkg/otp"
	"vihi-user-service/pkg/password"
	usernamepkg "vihi-user-service/pkg/username"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/google/uuid"
)

// Publisher is the interface for publishing OTP and user events (allows mocking in tests).
type Publisher interface {
	PublishEmailOTP(ctx context.Context, email, userName, otp, templateName, subject string) error
	PublishSMSOTP(ctx context.Context, phone, otp, templateName, androidSmsRetrieverAppHash string) error
	PublishFollowEvent(
		ctx context.Context,
		eventID, aggregateKey, followerID, followingID string,
		followerCount int64,
		reciprocalFollowExists *bool,
		followerDisplayName, followerUsername, followerAvatarURL string,
	) error
	PublishUnfollowEvent(
		ctx context.Context,
		eventID, aggregateKey, followerID, followingID string,
		reciprocalFollowExists *bool,
	) error
	PublishAccountDeletionEvent(ctx context.Context, eventType, eventID, aggregateKey string, data map[string]any) error
	PublishProviderApplicationDecision(ctx context.Context, eventType, userID, reason string) error
}

type PresenceHooks interface {
	InvalidateUsers(ctx context.Context, userIDs ...uuid.UUID)
}

type BlockPolicyChecker interface {
	CanBlockUsers(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, string, string, error)
}

// GoogleOAuthProvider is the interface for Google OAuth (allows mocking in tests).
type GoogleOAuthProvider interface {
	VerifyIDToken(ctx context.Context, idToken string) (*google.GoogleTokenClaims, error)
	GetAuthURL(redirectURI, state string) string
	ExchangeCodeAndVerify(ctx context.Context, code, redirectURI string) (*google.GoogleTokenClaims, error)
}

// getPasswordValidationConfig returns password validation config from service config
func (s *UserService) getPasswordValidationConfig() *password.ValidationConfig {
	return &password.ValidationConfig{
		MinLength:        s.config.Password.MinLength,
		RequireUppercase: s.config.Password.RequireUppercase,
		RequireLowercase: s.config.Password.RequireLowercase,
		RequireNumber:    s.config.Password.RequireNumber,
		RequireSpecial:   s.config.Password.RequireSpecial,
	}
}

type UserService struct {
	professionalImportRepo repository.ProfessionalImportRepository

	userRepo      repository.UserRepository
	sessionRepo   repository.SessionRepository
	sessionCache  repository.SessionCache
	followRepo    repository.FollowRepository
	otpRepo       repository.OTPRepository
	phoneOTPRepo  repository.PhoneOTPRepository
	blockRepo     repository.BlockRepository
	jwtManager    *auth.JWTManager
	googleOAuth   GoogleOAuthProvider
	natsPublisher Publisher
	config        *config.Config
	s3Client      *s3.Client
	presignClient *s3.PresignClient
	presenceHooks PresenceHooks
	blockPolicy   BlockPolicyChecker

	supportTicketRepo  repository.SupportTicketRepository
	supportUploadCache repository.SupportUploadSessionCache

	providerProfileRepo repository.ProviderProfileRepository
	servicePackageRepo  repository.ServicePackageRepository
	savedProviderRepo   repository.SavedProviderRepository
	clientAddressRepo   repository.ClientAddressRepository
	servedAreaRepo      repository.ServedAreaRepository

	// catalogResolver validates provider packages against admin-curated catalog
	// item price caps (booking-service). Optional; nil = validation skipped.
	catalogResolver CatalogItemResolver

	// verificationResolver reads a user's selfie+Aadhaar verification state from
	// verification-service to gate SubmitProviderApplication. Trust gate: nil or
	// an error fails the submit CLOSED.
	verificationResolver VerificationSummaryResolver
}

const (
	AccountDeletionEventScheduled = "vihi.user.account_deletion.scheduled"
	AccountDeletionEventCancelled = "vihi.user.account_deletion.cancelled"
	AccountDeletionEventPurge     = "vihi.user.account_deletion.purge_requested"
	AccountDeletionEventCompleted = "vihi.user.account_deletion.cleanup_completed"

	// Provider application decision events (mirror pkg/nats values; kept local
	// so the service layer needn't import the nats package).
	ProviderDecisionEventApproved = "vihi.user.provider_application.approved"
	ProviderDecisionEventRejected = "vihi.user.provider_application.rejected"

	accountDeletionUserTaskName = "user"
)

func NewUserService(
	userRepo repository.UserRepository,
	sessionRepo repository.SessionRepository,
	sessionCache repository.SessionCache,
	followRepo repository.FollowRepository,
	otpRepo repository.OTPRepository,
	phoneOTPRepo repository.PhoneOTPRepository,
	blockRepo repository.BlockRepository,
	jwtManager *auth.JWTManager,
	googleOAuth GoogleOAuthProvider,
	natsPublisher Publisher,
	s3Client *s3.Client,
	blockPolicy BlockPolicyChecker,
	cfg *config.Config,
) *UserService {
	return &UserService{
		userRepo:      userRepo,
		sessionRepo:   sessionRepo,
		sessionCache:  sessionCache,
		followRepo:    followRepo,
		otpRepo:       otpRepo,
		phoneOTPRepo:  phoneOTPRepo,
		blockRepo:     blockRepo,
		jwtManager:    jwtManager,
		googleOAuth:   googleOAuth,
		natsPublisher: natsPublisher,
		s3Client:      s3Client,
		presignClient: s3.NewPresignClient(s3Client),
		blockPolicy:   blockPolicy,
		config:        cfg,
	}
}

func (s *UserService) SetPresenceHooks(hooks PresenceHooks) {
	s.presenceHooks = hooks
}

func (s *UserService) SetSupportTicketDependencies(repo repository.SupportTicketRepository, cache repository.SupportUploadSessionCache) {
	s.supportTicketRepo = repo
	s.supportUploadCache = cache
}

// SetProviderAccountDependencies wires the provider + client-account repositories
// (celebrations pivot). Kept as a setter so existing NewUserService callers and
// tests don't need to change.
func (s *UserService) SetProviderAccountDependencies(
	providerProfileRepo repository.ProviderProfileRepository,
	servicePackageRepo repository.ServicePackageRepository,
	savedProviderRepo repository.SavedProviderRepository,
	clientAddressRepo repository.ClientAddressRepository,
) {
	s.providerProfileRepo = providerProfileRepo
	s.servicePackageRepo = servicePackageRepo
	s.savedProviderRepo = savedProviderRepo
	s.clientAddressRepo = clientAddressRepo
}

// SetServiceabilityDependencies wires the served-areas repository (Lumé pivot).
// Kept as a separate setter so existing SetProviderAccountDependencies callers
// and tests don't need to change.
func (s *UserService) SetServiceabilityDependencies(servedAreaRepo repository.ServedAreaRepository) {
	s.servedAreaRepo = servedAreaRepo
}

// User CRUD operations

func (s *UserService) Register(ctx context.Context, username, email, pwd, phone string) (*models.User, error) {
	// Validate password strength
	if err := password.Validate(pwd, s.getPasswordValidationConfig()); err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, err.Error(), map[string]string{"password": err.Error()})
	}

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

	// Create user (Unverified by default)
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
		Verified:     false,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := s.userRepo.Create(ctx, user); err != nil {
		return nil, err
	}

	// Send Verification OTP
	_, err = s.SendOTP(ctx, user.ID, "email_verification", "email")
	if err != nil {
		// Compensation: invalid state (registration succeeded but verification failed).
		// Delete the user so the client can retry cleanly.
		_ = s.userRepo.Delete(ctx, user.ID)
		return nil, err
	}

	return user, nil
}

func (s *UserService) ResendRegisterOTP(ctx context.Context, email string) (bool, string, int64, error) {
	user, err := s.userRepo.GetByEmail(ctx, email)
	if err != nil {
		return false, "", 0, err
	}

	if user.Verified {
		return false, "User already verified", 0, errutil.ErrPermissionDenied
	}

	// 1. Check for existing valid OTP (unexpired and unverified)
	existingOTP, err := s.otpRepo.GetLatestByUserAndType(ctx, user.ID, "email_verification")
	if err != nil && err != errutil.ErrNotFound {
		return false, "", 0, err
	}

	if existingOTP != nil && existingOTP.ExpiresAt.After(time.Now()) && existingOTP.VerifiedAt == nil {
		// Check cooldown
		timeSinceLastSent := time.Since(existingOTP.LastSentAt)
		if timeSinceLastSent < s.config.OTP.Cooldown {
			retryAfter := int64(s.config.OTP.Cooldown.Seconds() - timeSinceLastSent.Seconds())
			if retryAfter < 1 {
				retryAfter = 1
			}
			return false, "Please wait before resending OTP", retryAfter, nil
		}

		// Cooldown passed - resend same OTP
		if user.Email == nil {
			return false, "", 0, errutil.NewInternalError(ctx, "unable to send OTP to this account")
		}
		if err := s.natsPublisher.PublishEmailOTP(ctx, *user.Email, user.Username, existingOTP.Code, s.config.OTP.EmailVerificationTemplate, s.config.OTP.EmailSubject); err != nil {
			return false, "", 0, err
		}

		// Update last_sent_at
		if err := s.otpRepo.UpdateLastSentAt(ctx, existingOTP.ID); err != nil {
			return false, "", 0, err
		}

		return true, "OTP resent successfully", int64(s.config.OTP.Cooldown.Seconds()), nil
	}

	// 2. No valid OTP exists - generate new one
	// Rate limit: max 5 OTP requests per 10 minutes
	recentCount, err := s.otpRepo.CountRecentByUserAndType(ctx, user.ID, "email_verification", 10*time.Minute)
	if err != nil {
		return false, "", 0, err
	}
	if recentCount >= 5 {
		return false, "", 600, errutil.NewRateLimitError(ctx, "too many OTP requests", 600)
	}

	// Generate new OTP
	code, err := otp.GenerateNumericOTP(6)
	if err != nil {
		return false, "", 0, err
	}

	now := time.Now()
	otpModel := &models.OTP{
		ID:         uuid.New(),
		UserID:     user.ID,
		Code:       code,
		Type:       "email_verification",
		Channel:    "email",
		Attempts:   0,
		ExpiresAt:  now.Add(s.config.OTP.Expiry),
		LastSentAt: now,
		CreatedAt:  now,
	}

	if err := s.otpRepo.CreateAndInvalidatePrevious(ctx, otpModel); err != nil {
		return false, "", 0, err
	}

	if user.Email == nil {
		return false, "", 0, errutil.NewInternalError(ctx, "unable to send OTP to this account")
	}
	if err := s.natsPublisher.PublishEmailOTP(ctx, *user.Email, user.Username, code, s.config.OTP.EmailVerificationTemplate, s.config.OTP.EmailSubject); err != nil {
		return false, "", 0, err
	}

	return true, "OTP sent successfully", int64(s.config.OTP.Cooldown.Seconds()), nil
}

func (s *UserService) VerifyRegisterOTP(ctx context.Context, email, code string) (*models.User, string, string, time.Time, error) {
	user, err := s.userRepo.GetByEmail(ctx, email)
	if err != nil {
		return nil, "", "", time.Time{}, err
	}

	if user.Verified {
		return nil, "", "", time.Time{}, errutil.ErrPermissionDenied
	}

	// Verify OTP (also calls MarkVerified for email_verification)
	verified, err := s.VerifyOTP(ctx, user.ID, code, "email_verification")
	if err != nil {
		return nil, "", "", time.Time{}, err
	}
	if !verified {
		return nil, "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Re-fetch user so response has Verified=true
	user, err = s.userRepo.GetByID(ctx, user.ID)
	if err != nil {
		return nil, "", "", time.Time{}, err
	}

	// Generate tokens (Log the user in)
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID, user.Username, user.Role)
	if err != nil {
		return nil, "", "", time.Time{}, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID, user.Role)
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
	if err := s.sessionCache.SetAccessToken(ctx, accessToken, s.config.Auth.AccessTokenExpiry); err != nil {
		// Best-effort; session is in DB, Redis write failed
	}

	return user, accessToken, refreshToken, accessExpires, nil
}

func (s *UserService) GetUser(ctx context.Context, id uuid.UUID) (*models.User, error) {
	return s.userRepo.GetByID(ctx, id)
}

// GetUserWithBlockCheck returns a user if the requester hasn't blocked them and vice versa
// If requesterID is nil (anonymous/public request), no block check is performed
func (s *UserService) GetUserWithBlockCheck(ctx context.Context, targetID uuid.UUID, requesterID *uuid.UUID) (*models.User, error) {
	// If requester is the same as target, skip block check
	if requesterID != nil && *requesterID == targetID {
		return s.userRepo.GetByID(ctx, targetID)
	}

	// Check blocks if requester is authenticated
	if requesterID != nil {
		blocked, err := s.blockRepo.IsBlockedEither(ctx, *requesterID, targetID)
		if err != nil {
			return nil, err
		}
		if blocked {
			return nil, errutil.NewPermissionDeniedError(ctx, "user not found", nil) // Don't reveal blocking
		}
	}

	return s.userRepo.GetByID(ctx, targetID)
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
		limit = s.config.Service.DefaultPageSize
	}
	if limit > s.config.Service.MaxPageSize {
		limit = s.config.Service.MaxPageSize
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

// checkUserBanned checks if a user is currently banned and returns an appropriate error
func (s *UserService) checkUserBanned(ctx context.Context, user *models.User) error {
	if !user.IsBannedNow() {
		return nil
	}

	var reason, bannedUntil string
	if user.BanReason != nil {
		reason = *user.BanReason
	}
	if user.BannedUntil != nil {
		bannedUntil = user.BannedUntil.Format(time.RFC3339)
	}

	return errutil.NewAccountSuspendedError(ctx, reason, bannedUntil)
}

func (s *UserService) Authenticate(ctx context.Context, email, pwd string) (*models.User, string, string, time.Time, error) {
	user, err := s.userRepo.GetByEmail(ctx, email)
	if err != nil {
		return nil, "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	if user.PasswordHash == nil || !password.Verify(pwd, *user.PasswordHash) {
		return nil, "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Check if user is verified
	if !user.Verified {
		return nil, "", "", time.Time{}, errutil.NewPermissionDeniedError(ctx, "account not verified", nil)
	}

	// Check if user is banned
	if err := s.checkUserBanned(ctx, user); err != nil {
		return nil, "", "", time.Time{}, err
	}

	// Generate tokens (include role for RBAC)
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID, user.Username, user.Role)
	if err != nil {
		return nil, "", "", time.Time{}, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID, user.Role)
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
	if err := s.sessionCache.SetAccessToken(ctx, accessToken, s.config.Auth.AccessTokenExpiry); err != nil {
		// Best-effort
	}

	return user, accessToken, refreshToken, accessExpires, nil
}

// VerifyPasswordForStaff validates a staff password without creating a normal
// app session. The admin-service owns staff MFA, sessions, and audit logging.
func (s *UserService) VerifyPasswordForStaff(ctx context.Context, email, pwd string) (*models.User, string, error) {
	user, err := s.userRepo.GetByEmail(ctx, email)
	if err != nil {
		return nil, "invalid_credentials", errutil.ErrUnauthenticated
	}
	if user.PasswordHash == nil || !password.Verify(pwd, *user.PasswordHash) {
		return nil, "invalid_credentials", errutil.ErrUnauthenticated
	}
	if !user.Verified {
		return nil, "account_not_verified", errutil.NewPermissionDeniedError(ctx, "account not verified", nil)
	}
	if err := s.checkUserBanned(ctx, user); err != nil {
		return nil, "account_suspended", err
	}
	return user, "", nil
}

func (s *UserService) ValidateToken(ctx context.Context, token string) (uuid.UUID, string, string, time.Time, bool, *time.Time, error) {
	claims, err := s.jwtManager.ValidateToken(token)
	if err != nil {
		return uuid.Nil, "", "", time.Time{}, false, nil, errutil.ErrUnauthenticated
	}

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		return uuid.Nil, "", "", time.Time{}, false, nil, errutil.ErrUnauthenticated
	}

	// Redis-only: session must exist (invalidated tokens are removed from Redis)
	exists, err := s.sessionCache.ExistsAccessToken(ctx, token)
	if err != nil || !exists {
		return uuid.Nil, "", "", time.Time{}, false, nil, errutil.ErrUnauthenticated
	}

	expiresAt := time.Time{}
	if claims.ExpiresAt != nil {
		expiresAt = claims.ExpiresAt.Time
	}

	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return uuid.Nil, "", "", time.Time{}, false, nil, errutil.ErrUnauthenticated
	}

	return userID, user.Username, user.Role, expiresAt, user.DeletionPending, user.DeletionScheduledAt, nil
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

	// Get user to get their current role (in case it was updated)
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return "", "", time.Time{}, errutil.ErrUnauthenticated
	}

	// Check if user is verified (unverified cannot refresh)
	if !user.Verified {
		return "", "", time.Time{}, errutil.NewPermissionDeniedError(ctx, "account not verified", nil)
	}

	if user.DeletionPending {
		return "", "", time.Time{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("account deletion pending"))
	}

	// Check if user is banned
	if err := s.checkUserBanned(ctx, user); err != nil {
		return "", "", time.Time{}, err
	}

	// Generate new tokens (include current role for RBAC)
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(userID, user.Username, user.Role)
	if err != nil {
		return "", "", time.Time{}, err
	}

	newRefreshToken, newRefreshExpires, err := s.jwtManager.GenerateRefreshToken(userID, user.Role)
	if err != nil {
		return "", "", time.Time{}, err
	}

	// Invalidate old access token in Redis before updating
	_ = s.sessionCache.DeleteByAccessToken(ctx, session.Token)

	// Update session with new tokens and expiry
	session.Token = accessToken
	session.RefreshToken = newRefreshToken
	session.ExpiresAt = newRefreshExpires
	session.UpdatedAt = time.Now()

	if err := s.sessionRepo.Update(ctx, session); err != nil {
		return "", "", time.Time{}, err
	}
	if err := s.sessionCache.SetAccessToken(ctx, accessToken, s.config.Auth.AccessTokenExpiry); err != nil {
		// Best-effort
	}

	return accessToken, newRefreshToken, accessExpires, nil
}

func (s *UserService) Logout(ctx context.Context, refreshToken string) error {
	session, err := s.sessionRepo.GetByRefreshToken(ctx, refreshToken)
	if err == nil {
		_ = s.sessionCache.DeleteByAccessToken(ctx, session.Token)
	}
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
		ID:         uuid.New(),
		UserID:     userID,
		Code:       code,
		Type:       otpType,
		Channel:    channel,
		ExpiresAt:  time.Now().Add(s.config.OTP.Expiry),
		CreatedAt:  time.Now(),
		LastSentAt: time.Now(),
	}

	if err := s.otpRepo.Create(ctx, otpModel); err != nil {
		return "", err
	}

	// Publish to NATS based on channel
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return "", err
	}

	switch channel {
	case "email":
		if user.Email == nil {
			return "", errutil.NewInternalError(ctx, "unable to send OTP to this account")
		}
		if err := s.natsPublisher.PublishEmailOTP(ctx, *user.Email, user.Username, code, s.config.OTP.EmailVerificationTemplate, s.config.OTP.EmailSubject); err != nil {
			// Log error but don't fail the operation since OTP is created?
			// Ideally we should fail, but for now lets return error
			return "", err
		}
	case "sms":
		if user.Phone == nil {
			return "", errutil.NewInternalError(ctx, "unable to send OTP to this account")
		}
		if err := s.natsPublisher.PublishSMSOTP(ctx, *user.Phone, code, s.config.OTP.SMSVerificationTemplate, ""); err != nil {
			return "", err
		}
	default:
		return "", errutil.NewInternalError(ctx, "invalid OTP channel")
	}

	return code, nil
}

func (s *UserService) VerifyOTP(ctx context.Context, userID uuid.UUID, code, otpType string) (bool, error) {
	// Get latest OTP for user/type FIRST (without checking code) to track all attempts
	otpModel, err := s.otpRepo.GetLatestByUserAndType(ctx, userID, otpType)
	if err != nil {
		return false, err
	}

	if otpModel.VerifiedAt != nil {
		return false, errutil.ErrInvalidArgument
	}

	// Check attempts (max 5) to prevent brute-force
	if otpModel.Attempts >= 5 {
		return false, errutil.NewInvalidArgumentError(ctx, "too many attempts, please request a new OTP", nil)
	}

	// Increment attempts BEFORE checking code to track all attempts including wrong ones
	if err := s.otpRepo.IncrementAttempts(ctx, otpModel.ID); err != nil {
		return false, err
	}

	// SECURITY: Use constant-time comparison to prevent timing attacks
	if !auth.ConstantTimeCompare(otpModel.Code, code) {
		return false, errutil.ErrUnauthenticated
	}

	if err := s.otpRepo.Verify(ctx, otpModel.ID); err != nil {
		return false, err
	}

	// specific handling for email verification
	if otpType == "email_verification" {
		if err := s.userRepo.MarkVerified(ctx, userID); err != nil {
			return false, err
		}
	}

	return true, nil
}

// Follow operations

func (s *UserService) FollowUser(ctx context.Context, followerID, followingID uuid.UUID) error {
	// Can't follow yourself
	if followerID == followingID {
		return errutil.ErrInvalidArgument
	}

	// Check if either user has blocked the other
	blocked, err := s.blockRepo.IsBlockedEither(ctx, followerID, followingID)
	if err != nil {
		return err
	}
	if blocked {
		return errutil.NewPermissionDeniedError(ctx, "cannot follow this user", nil)
	}

	follow := &models.Follow{
		FollowerID:  followerID,
		FollowingID: followingID,
		CreatedAt:   time.Now(),
	}
	if err := s.followRepo.Create(ctx, follow); err != nil {
		return err
	}

	if s.natsPublisher == nil {
		return nil
	}

	followerCount, _ := s.followRepo.CountFollowers(ctx, followingID)
	followerDisplayName := ""
	followerUsername := ""
	followerAvatarURL := ""
	if follower, getErr := s.userRepo.GetByID(ctx, followerID); getErr == nil && follower != nil {
		firstName := ""
		lastName := ""
		if follower.FirstName != nil {
			firstName = strings.TrimSpace(*follower.FirstName)
		}
		if follower.LastName != nil {
			lastName = strings.TrimSpace(*follower.LastName)
		}
		followerDisplayName = strings.TrimSpace(firstName + " " + lastName)
		followerUsername = strings.TrimSpace(follower.Username)
		if followerDisplayName == "" {
			followerDisplayName = followerUsername
		}
		if follower.AvatarURL != nil {
			followerAvatarURL = strings.TrimSpace(*follower.AvatarURL)
		}
	}
	reciprocalFollowExists := s.followIsFollowing(ctx, followingID, followerID)
	_ = s.natsPublisher.PublishFollowEvent(
		ctx,
		stableFollowEventID("follow", followerID, followingID, follow.CreatedAt),
		followAggregateKey(followingID, followerID),
		followerID.String(),
		followingID.String(),
		followerCount,
		reciprocalFollowExists,
		followerDisplayName,
		followerUsername,
		followerAvatarURL,
	)
	s.invalidatePresenceUsers(ctx, followerID, followingID)
	return nil
}

func (s *UserService) UnfollowUser(ctx context.Context, followerID, followingID uuid.UUID) error {
	removedFollow, err := s.followRepo.Delete(ctx, followerID, followingID)
	if err != nil && !errors.Is(err, errutil.ErrNotFound) {
		return err
	}

	if s.natsPublisher != nil && removedFollow != nil {
		reciprocalFollowExists := s.followIsFollowing(ctx, followingID, followerID)
		_ = s.natsPublisher.PublishUnfollowEvent(
			ctx,
			stableFollowEventID("unfollow", followerID, followingID, removedFollow.CreatedAt),
			followAggregateKey(followingID, followerID),
			followerID.String(),
			followingID.String(),
			reciprocalFollowExists,
		)
	}
	s.invalidatePresenceUsers(ctx, followerID, followingID)

	if errors.Is(err, errutil.ErrNotFound) {
		return nil
	}
	return err
}

func (s *UserService) GetFollowers(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, int64, error) {
	if limit <= 0 {
		limit = s.config.Service.DefaultPageSize
	}
	if limit > s.config.Service.MaxPageSize {
		limit = s.config.Service.MaxPageSize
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
		limit = s.config.Service.DefaultPageSize
	}
	if limit > s.config.Service.MaxPageSize {
		limit = s.config.Service.MaxPageSize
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

// IsFollowing returns true if followerID follows followingID.
func (s *UserService) IsFollowing(ctx context.Context, followerID, followingID uuid.UUID) (bool, error) {
	return s.followRepo.IsFollowing(ctx, followerID, followingID)
}

// IsFollowingBatch returns a map of followingID -> true for each ID that followerID follows.
func (s *UserService) IsFollowingBatch(ctx context.Context, followerID uuid.UUID, followingIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	return s.followRepo.IsFollowingBatch(ctx, followerID, followingIDs)
}

func (s *UserService) GetFollowRelationshipBatch(ctx context.Context, viewerID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]models.FollowRelationship, error) {
	if viewerID == uuid.Nil || len(targetIDs) == 0 {
		return map[uuid.UUID]models.FollowRelationship{}, nil
	}
	return s.followRepo.GetRelationshipBatch(ctx, viewerID, targetIDs)
}

func (s *UserService) followIsFollowing(ctx context.Context, followerID, followingID uuid.UUID) *bool {
	exists, err := s.followRepo.IsFollowing(ctx, followerID, followingID)
	if err != nil {
		return nil
	}
	return &exists
}

func stableFollowEventID(action string, followerID, followingID uuid.UUID, createdAt time.Time) string {
	seed := fmt.Sprintf("user-follow:%s:%s:%s", action, followerID.String(), followingID.String())
	if !createdAt.IsZero() {
		seed = fmt.Sprintf("%s:%d", seed, createdAt.UTC().UnixNano())
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(seed)).String()
}

func followAggregateKey(viewerID, actorID uuid.UUID) string {
	return fmt.Sprintf("follow.received:%s:%s", viewerID.String(), actorID.String())
}

// normalizePhone normalizes E.164 for comparison (handles optional spaces).
func normalizePhone(phone string) string {
	s := strings.TrimSpace(phone)
	return strings.ReplaceAll(s, " ", "")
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
// - When creating new OTP, old unverified OTPs are automatically invalidated
func (s *UserService) SendPhoneLoginOTP(ctx context.Context, phone, androidSmsRetrieverAppHash string) (bool, int64, error) {
	// Validate phone format (E.164)
	phone = strings.TrimSpace(phone)
	if !strings.HasPrefix(phone, "+") {
		return false, 0, errutil.NewInvalidArgumentError(ctx, "phone must be in E.164 format", map[string]string{"phone": "must start with +"})
	}

	// App reviewer: test phone branch (skip SMS, use fixed OTP)
	if s.config.OTP.IsTestReviewerEnabled() && normalizePhone(phone) == normalizePhone(s.config.OTP.TestReviewerPhone) {
		existingOTP, err := s.phoneOTPRepo.GetLatestByPhone(ctx, phone)
		if err != nil && err != errutil.ErrNotFound {
			return false, 0, err
		}
		if existingOTP != nil && existingOTP.ExpiresAt.After(time.Now()) && existingOTP.VerifiedAt == nil {
			timeSinceLastSent := time.Since(existingOTP.LastSentAt)
			if timeSinceLastSent < s.config.OTP.Cooldown {
				retryAfter := int64(s.config.OTP.Cooldown.Seconds() - timeSinceLastSent.Seconds())
				if retryAfter < 1 {
					retryAfter = 1
				}
				return false, retryAfter, nil
			}
			s.phoneOTPRepo.UpdateLastSentAt(ctx, existingOTP.ID)
			return true, int64(s.config.OTP.Cooldown.Seconds()), nil
		}
		recentCount, err := s.phoneOTPRepo.CountRecentByPhone(ctx, phone, 10*time.Minute)
		if err != nil {
			return false, 0, err
		}
		if recentCount >= 5 {
			return false, 600, errutil.NewRateLimitError(ctx, "too many OTP requests, please try again later", 600)
		}
		now := time.Now()
		otpModel := &models.PhoneLoginOTP{
			ID:         uuid.New(),
			Phone:      phone,
			Code:       s.config.OTP.TestReviewerOTP,
			Attempts:   0,
			ExpiresAt:  now.Add(s.config.OTP.Expiry),
			LastSentAt: now,
			CreatedAt:  now,
		}
		if err := s.phoneOTPRepo.CreateAndInvalidatePrevious(ctx, otpModel); err != nil {
			return false, 0, err
		}
		return true, int64(s.config.OTP.Cooldown.Seconds()), nil
	}

	// Check for existing valid OTP (unexpired and unverified)
	existingOTP, err := s.phoneOTPRepo.GetLatestByPhone(ctx, phone)
	if err != nil && err != errutil.ErrNotFound {
		return false, 0, err
	}

	// If there's a valid unexpired, unverified OTP, resend it
	if existingOTP != nil && existingOTP.ExpiresAt.After(time.Now()) && existingOTP.VerifiedAt == nil {
		// Check cooldown before resending
		timeSinceLastSent := time.Since(existingOTP.LastSentAt)
		if timeSinceLastSent < s.config.OTP.Cooldown {
			retryAfter := int64(s.config.OTP.Cooldown.Seconds() - timeSinceLastSent.Seconds())
			if retryAfter < 1 {
				retryAfter = 1
			}
			return false, retryAfter, nil
		}

		// Cooldown passed - resend the same OTP
		if err := s.natsPublisher.PublishSMSOTP(ctx, phone, existingOTP.Code, s.config.OTP.SMSVerificationTemplate, androidSmsRetrieverAppHash); err != nil {
			return false, 0, err
		}

		// Update last_sent_at timestamp
		s.phoneOTPRepo.UpdateLastSentAt(ctx, existingOTP.ID)

		return true, int64(s.config.OTP.Cooldown.Seconds()), nil
	}

	// No valid OTP exists (expired or verified) - generate a new one
	// Rate limit: max 5 OTP requests per 10 minutes
	recentCount, err := s.phoneOTPRepo.CountRecentByPhone(ctx, phone, 10*time.Minute)
	if err != nil {
		return false, 0, err
	}
	if recentCount >= 5 {
		return false, 600, errutil.NewRateLimitError(ctx, "too many OTP requests, please try again later", 600)
	}

	// Generate new OTP
	code, err := otp.GenerateNumericOTP(6)
	if err != nil {
		return false, 0, err
	}

	// Create phone login OTP and invalidate all previous unverified OTPs
	now := time.Now()
	otpModel := &models.PhoneLoginOTP{
		ID:         uuid.New(),
		Phone:      phone,
		Code:       code,
		Attempts:   0,
		ExpiresAt:  now.Add(s.config.OTP.Expiry),
		LastSentAt: now,
		CreatedAt:  now,
	}

	if err := s.phoneOTPRepo.CreateAndInvalidatePrevious(ctx, otpModel); err != nil {
		return false, 0, err
	}

	// Publish to NATS
	if err := s.natsPublisher.PublishSMSOTP(ctx, phone, code, s.config.OTP.SMSVerificationTemplate, androidSmsRetrieverAppHash); err != nil {
		return false, 0, err
	}

	// Success: new OTP sent, return cooldown period
	return true, int64(s.config.OTP.Cooldown.Seconds()), nil
}

// VerifyPhoneLoginOTP verifies the OTP and logs in or creates a new user
func (s *UserService) VerifyPhoneLoginOTP(ctx context.Context, phone, code, deviceID, deviceName string) (*models.User, string, string, time.Time, bool, error) {
	phone = strings.TrimSpace(phone)

	// Get latest OTP for phone FIRST (without checking code) to track all attempts
	otpModel, err := s.phoneOTPRepo.GetLatestByPhone(ctx, phone)
	if err != nil {
		return nil, "", "", time.Time{}, false, errutil.ErrUnauthenticated
	}

	// Check if already verified
	if otpModel.VerifiedAt != nil {
		return nil, "", "", time.Time{}, false, errutil.NewInvalidArgumentError(ctx, "OTP already used", nil)
	}

	// Check attempts (max 5)
	if otpModel.Attempts >= 5 {
		return nil, "", "", time.Time{}, false, errutil.NewInvalidArgumentError(ctx, "too many attempts, please request a new OTP", nil)
	}

	// Increment attempts BEFORE checking code to track all attempts including wrong ones
	if err := s.phoneOTPRepo.IncrementAttempts(ctx, otpModel.ID); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// SECURITY: Use constant-time comparison to prevent timing attacks
	if !auth.ConstantTimeCompare(otpModel.Code, code) {
		return nil, "", "", time.Time{}, false, errutil.ErrUnauthenticated
	}

	// Mark as verified
	if err := s.phoneOTPRepo.Verify(ctx, otpModel.ID); err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	// A verified phone can claim a staff-prepared import without creating a
	// second account. No phone is attached before this successful OTP check.
	var user *models.User
	if s.professionalImportRepo != nil {
		user, err = s.professionalImportRepo.ClaimPending(ctx, phone)
		if err != nil {
			return nil, "", "", time.Time{}, false, err
		}
	}
	if user == nil {
		user, err = s.userRepo.GetByPhone(ctx, phone)
	}
	isNewUser := false
	if err == errutil.ErrNotFound {
		// Create new user with auto-generated username
		username, err := s.generateUniqueUsername(ctx)
		if err != nil {
			return nil, "", "", time.Time{}, false, err
		}

		phonePtr := &phone
		user = &models.User{
			ID:           uuid.New(),
			Username:     username,
			Phone:        phonePtr, // Phone is set only after verification
			AuthProvider: "phone",
			Verified:     true, // Phone login implies verification
			CreatedAt:    time.Now(),
			UpdatedAt:    time.Now(),
		}

		if err := s.userRepo.Create(ctx, user); err != nil {
			return nil, "", "", time.Time{}, false, err
		}
		isNewUser = true
	} else if err != nil {
		return nil, "", "", time.Time{}, false, err
	} else {
		// Existing user logging in via phone - phone OTP verification implies they're verified
		// Check banned first
		if err := s.checkUserBanned(ctx, user); err != nil {
			return nil, "", "", time.Time{}, false, err
		}
		// // Ensure verified flag is set (fixes legacy users created before verified field was added)
		// if !user.Verified {
		// 	user.Verified = true
		// 	if err := s.userRepo.Update(ctx, user); err != nil {
		// 		return nil, "", "", time.Time{}, false, err
		// 	}
		// }
	}

	// Generate tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID, user.Username, user.Role)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID, user.Role)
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
	if err := s.sessionCache.SetAccessToken(ctx, accessToken, s.config.Auth.AccessTokenExpiry); err != nil {
		// Best-effort
	}

	return user, accessToken, refreshToken, accessExpires, isNewUser, nil
}

// generateUniqueUsername generates a unique username
func (s *UserService) generateUniqueUsername(ctx context.Context) (string, error) {
	maxAttempts := 10
	for i := 0; i < maxAttempts; i++ {
		username, err := usernamepkg.GenerateRandomUsername()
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
	return "", errutil.NewInternalError(ctx, "unable to complete registration, please try again")
}

// enforceSessionLimits enforces the maximum number of sessions per user
func (s *UserService) enforceSessionLimits(ctx context.Context, userID uuid.UUID) error {
	count, err := s.sessionRepo.CountByUserID(ctx, userID)
	if err != nil {
		return err
	}

	if count >= s.config.Service.MaxSessionsPerUser {
		// Delete oldest sessions, keeping max-1
		if err := s.sessionRepo.DeleteOldestByUserID(ctx, userID, s.config.Service.MaxSessionsPerUser-1); err != nil {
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
				// Check if existing user is banned before linking
				if err := s.checkUserBanned(ctx, existingUser); err != nil {
					return nil, "", "", time.Time{}, false, err
				}
				// Link Google account to existing user; Google attests email
				existingUser.GoogleID = &claims.Sub
				existingUser.Verified = true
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
				ID:           uuid.New(),
				Username:     username,
				Email:        emailPtr, // Email from Google is considered verified
				GoogleID:     googleIDPtr,
				AuthProvider: "google",
				Verified:     true, // Google login from token implies verification
				CreatedAt:    time.Now(),
				UpdatedAt:    time.Now(),
			}
			// Populate profile from Google claims when available
			if claims.GivenName != "" {
				user.FirstName = &claims.GivenName
			}
			if claims.FamilyName != "" {
				user.LastName = &claims.FamilyName
			}
			if claims.Picture != "" {
				user.AvatarURL = &claims.Picture
			}

			// Re-check Google ID before Create to avoid duplicate under race (no DB unique constraint).
			existingByGoogleID, recheckErr := s.userRepo.GetByGoogleID(ctx, claims.Sub)
			if recheckErr == nil {
				user = existingByGoogleID
			} else if recheckErr != errutil.ErrNotFound {
				return nil, "", "", time.Time{}, false, recheckErr
			} else {
				if err := s.userRepo.Create(ctx, user); err != nil {
					return nil, "", "", time.Time{}, false, err
				}
				isNewUser = true
			}
		}
	} else if err != nil {
		return nil, "", "", time.Time{}, false, err
	} else {
		// User found by Google ID - ensure verified (Google attests identity), then check banned
		user.Verified = true
		if err := s.userRepo.Update(ctx, user); err != nil {
			return nil, "", "", time.Time{}, false, err
		}
		if err := s.checkUserBanned(ctx, user); err != nil {
			return nil, "", "", time.Time{}, false, err
		}
	}

	// Generate tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID, user.Username, user.Role)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID, user.Role)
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
	if err := s.sessionCache.SetAccessToken(ctx, accessToken, s.config.Auth.AccessTokenExpiry); err != nil {
		// Best-effort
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
				// User exists with this email but no Google ID linked - link it; Google attests email
				existingUser.GoogleID = &claims.Sub
				existingUser.Verified = true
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
				ID:           uuid.New(),
				Username:     username,
				Email:        emailPtr, // Email from Google is considered verified
				GoogleID:     googleIDPtr,
				AuthProvider: "google",
				Verified:     true, // Google login from token implies verification
				CreatedAt:    time.Now(),
				UpdatedAt:    time.Now(),
			}
			// Populate profile from Google claims when available
			if claims.GivenName != "" {
				user.FirstName = &claims.GivenName
			}
			if claims.FamilyName != "" {
				user.LastName = &claims.FamilyName
			}
			if claims.Picture != "" {
				user.AvatarURL = &claims.Picture
			}

			// Re-check Google ID before Create to avoid duplicate under race (no DB unique constraint).
			existingByGoogleID, recheckErr := s.userRepo.GetByGoogleID(ctx, claims.Sub)
			if recheckErr == nil {
				user = existingByGoogleID
			} else if recheckErr != errutil.ErrNotFound {
				return nil, "", "", time.Time{}, false, recheckErr
			} else {
				if err := s.userRepo.Create(ctx, user); err != nil {
					return nil, "", "", time.Time{}, false, err
				}
				isNewUser = true
			}
		}
	} else if err != nil {
		return nil, "", "", time.Time{}, false, err
	} else {
		// User found by Google ID - ensure verified (Google attests identity)
		user.Verified = true
		if err := s.userRepo.Update(ctx, user); err != nil {
			return nil, "", "", time.Time{}, false, err
		}
	}

	// Generate tokens
	accessToken, accessExpires, err := s.jwtManager.GenerateAccessToken(user.ID, user.Username, user.Role)
	if err != nil {
		return nil, "", "", time.Time{}, false, err
	}

	refreshToken, refreshExpires, err := s.jwtManager.GenerateRefreshToken(user.ID, user.Role)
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
	if err := s.sessionCache.SetAccessToken(ctx, accessToken, s.config.Auth.AccessTokenExpiry); err != nil {
		// Best-effort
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

// invalidateSessionsForUser removes all sessions for a user from DB and Redis (optionally excluding one session).
func (s *UserService) invalidateSessionsForUser(ctx context.Context, userID uuid.UUID, excludeSessionID *uuid.UUID) (int64, error) {
	sessions, err := s.sessionRepo.GetByUserID(ctx, userID)
	if err != nil {
		return 0, err
	}
	var tokens []string
	for _, sess := range sessions {
		if excludeSessionID != nil && sess.ID == *excludeSessionID {
			continue
		}
		tokens = append(tokens, sess.Token)
	}
	if len(tokens) > 0 {
		_ = s.sessionCache.DeleteByAccessTokens(ctx, tokens)
	}
	return s.sessionRepo.DeleteAllByUserID(ctx, userID, excludeSessionID)
}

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

	var accessToken string
	found := false
	for _, sess := range sessions {
		if sess.ID == sessionID {
			accessToken = sess.Token
			found = true
			break
		}
	}
	if !found {
		return errutil.ErrNotFound
	}

	_ = s.sessionCache.DeleteByAccessToken(ctx, accessToken)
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

// Set Email (add or change email with OTP verification)

// InitiateSetEmail starts the process of setting email by sending an OTP to the new email
// Returns (sent bool, retryAfterSeconds int64, isChange bool, error)
// isChange is true if user already has an email (changing), false if adding new email
func (s *UserService) InitiateSetEmail(ctx context.Context, userID uuid.UUID, email string) (bool, int64, bool, error) {
	// Validate email format and normalize to lowercase
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false, 0, false, errutil.NewInvalidArgumentError(ctx, "email cannot be empty", nil)
	}

	// Get user to verify they exist and get username for email
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return false, 0, false, err
	}

	// Determine if this is a change or new addition
	isChange := user.Email != nil && *user.Email != ""

	// Check if the email is already in use by another user
	existingUser, err := s.userRepo.GetByEmail(ctx, email)
	if err == nil && existingUser.ID != userID {
		return false, 0, isChange, errutil.NewInvalidArgumentError(ctx, "email already in use", map[string]string{"email": "this email is already registered"})
	}
	if err != nil && err != errutil.ErrNotFound {
		return false, 0, isChange, err
	}

	// Check if same as current email
	if user.Email != nil && *user.Email == email {
		return false, 0, isChange, errutil.NewInvalidArgumentError(ctx, "email must be different from current email", nil)
	}

	otpType := "set_email"

	// Check for existing valid OTP for this user+type+email
	existingOTP, err := s.otpRepo.GetLatestByUserAndType(ctx, userID, otpType)
	if err != nil && err != errutil.ErrNotFound {
		return false, 0, isChange, err
	}

	// If there's a valid unexpired OTP with matching email, resend it
	if existingOTP != nil && existingOTP.ExpiresAt.After(time.Now()) && existingOTP.VerifiedAt == nil {
		// Check if metadata matches the email (case-insensitive)
		if existingOTP.Metadata != nil && strings.EqualFold(s.getMetadataValue(*existingOTP.Metadata, "email"), email) {
			// Check cooldown before resending
			timeSinceLastSent := time.Since(existingOTP.LastSentAt)
			if timeSinceLastSent < s.config.OTP.Cooldown {
				retryAfter := int64(s.config.OTP.Cooldown.Seconds() - timeSinceLastSent.Seconds())
				if retryAfter < 1 {
					retryAfter = 1
				}
				return false, retryAfter, isChange, nil
			}

			// Resend the same OTP
			if err := s.natsPublisher.PublishEmailOTP(ctx, email, user.Username, existingOTP.Code, s.config.OTP.EmailSetEmailTemplate, s.config.OTP.EmailSetEmailSubject); err != nil {
				return false, 0, isChange, err
			}

			// Update last_sent_at
			s.otpRepo.UpdateLastSentAt(ctx, existingOTP.ID)

			return true, int64(s.config.OTP.Cooldown.Seconds()), isChange, nil
		}
	}

	// No valid OTP exists (expired or different email) - create new one
	// Rate limit: max 5 OTP requests per 10 minutes
	recentCount, err := s.otpRepo.CountRecentByUserAndType(ctx, userID, otpType, 10*time.Minute)
	if err != nil {
		return false, 0, isChange, err
	}
	if recentCount >= 5 {
		return false, 600, isChange, errutil.NewRateLimitError(ctx, "too many OTP requests, please try again later", 600)
	}

	// Generate new OTP
	code, err := otp.GenerateNumericOTP(6)
	if err != nil {
		return false, 0, isChange, err
	}

	// Create metadata JSON with email (lowercase for consistency)
	metadataBytes, _ := json.Marshal(map[string]string{"email": email})
	metadata := string(metadataBytes)

	// Create OTP and invalidate all previous unverified OTPs for this user+type
	now := time.Now()
	otpModel := &models.OTP{
		ID:         uuid.New(),
		UserID:     userID,
		Code:       code,
		Type:       otpType,
		Channel:    "email",
		Metadata:   &metadata,
		Attempts:   0,
		ExpiresAt:  now.Add(s.config.OTP.Expiry),
		LastSentAt: now,
	}

	if err := s.otpRepo.CreateAndInvalidatePrevious(ctx, otpModel); err != nil {
		return false, 0, isChange, err
	}

	// Send email OTP
	if err := s.natsPublisher.PublishEmailOTP(ctx, email, user.Username, code, s.config.OTP.EmailSetEmailTemplate, s.config.OTP.EmailSetEmailSubject); err != nil {
		return false, 0, isChange, err
	}

	return true, int64(s.config.OTP.Cooldown.Seconds()), isChange, nil
}

// ConfirmSetEmail verifies the OTP and sets the email address
func (s *UserService) ConfirmSetEmail(ctx context.Context, userID uuid.UUID, email, code string) (*models.User, error) {
	// Normalize email to lowercase (must match InitiateSetEmail)
	email = strings.ToLower(strings.TrimSpace(email))
	otpType := "set_email"

	// Get latest OTP FIRST (without checking code) to track all attempts
	otpModel, err := s.otpRepo.GetLatestByUserAndType(ctx, userID, otpType)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid or expired OTP", nil)
	}

	// Check if already verified
	if otpModel.VerifiedAt != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "OTP already used", nil)
	}

	// Check attempts (max 5) to prevent brute-force
	if otpModel.Attempts >= 5 {
		return nil, errutil.NewInvalidArgumentError(ctx, "too many attempts, please request a new OTP", nil)
	}

	// Increment attempts BEFORE checking code to track all attempts including wrong ones
	if err := s.otpRepo.IncrementAttempts(ctx, otpModel.ID); err != nil {
		return nil, err
	}

	// SECURITY: Use constant-time comparison to prevent timing attacks
	if !auth.ConstantTimeCompare(otpModel.Code, code) {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid or expired OTP", nil)
	}

	// Verify the email matches what was requested (from metadata)
	// Use case-insensitive comparison for backwards compatibility with existing OTPs
	storedEmail := ""
	if otpModel.Metadata != nil {
		storedEmail = s.getMetadataValue(*otpModel.Metadata, "email")
	}

	if storedEmail == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "OTP metadata is missing or invalid, please request a new OTP", nil)
	}

	if !strings.EqualFold(storedEmail, email) {
		return nil, errutil.NewInvalidArgumentError(ctx, "email does not match the OTP request", nil)
	}

	// Check if email is still available (might have been taken since OTP was sent)
	existingUser, err := s.userRepo.GetByEmail(ctx, email)
	if err == nil && existingUser.ID != userID {
		return nil, errutil.NewInvalidArgumentError(ctx, "email is no longer available", nil)
	}
	if err != nil && err != errutil.ErrNotFound {
		return nil, err
	}

	// Mark OTP as verified
	if err := s.otpRepo.Verify(ctx, otpModel.ID); err != nil {
		return nil, err
	}

	// Update user's email (only set after verification)
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	user.Email = &email
	user.UpdatedAt = time.Now()

	if err := s.userRepo.Update(ctx, user); err != nil {
		return nil, err
	}

	return s.userRepo.GetByID(ctx, userID)
}

// Set Phone (add or change phone with OTP verification)

// InitiateSetPhone starts the process of setting phone by sending an OTP to the new phone
// Returns (sent bool, retryAfterSeconds int64, isChange bool, error)
// isChange is true if user already has a phone (changing), false if adding new phone
func (s *UserService) InitiateSetPhone(ctx context.Context, userID uuid.UUID, phone string) (bool, int64, bool, error) {
	// Validate phone format (E.164)
	phone = strings.TrimSpace(phone)
	if !strings.HasPrefix(phone, "+") {
		return false, 0, false, errutil.NewInvalidArgumentError(ctx, "phone must be in E.164 format", map[string]string{"phone": "must start with +"})
	}

	// Get user to verify they exist
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return false, 0, false, err
	}

	// Determine if this is a change or new addition
	isChange := user.Phone != nil && *user.Phone != ""

	// Check if the phone is already in use by another user
	existingUser, err := s.userRepo.GetByPhone(ctx, phone)
	if err == nil && existingUser.ID != userID {
		return false, 0, isChange, errutil.NewInvalidArgumentError(ctx, "phone number already in use", map[string]string{"phone": "this phone is already registered"})
	}
	if err != nil && err != errutil.ErrNotFound {
		return false, 0, isChange, err
	}

	// Check if same as current phone
	if user.Phone != nil && *user.Phone == phone {
		return false, 0, isChange, errutil.NewInvalidArgumentError(ctx, "phone must be different from current phone", nil)
	}

	otpType := "set_phone"

	// Check for existing valid OTP for this user+type+phone
	existingOTP, err := s.otpRepo.GetLatestByUserAndType(ctx, userID, otpType)
	if err != nil && err != errutil.ErrNotFound {
		return false, 0, isChange, err
	}

	// If there's a valid unexpired OTP with matching phone, resend it
	if existingOTP != nil && existingOTP.ExpiresAt.After(time.Now()) && existingOTP.VerifiedAt == nil {
		// Check if metadata matches the phone
		if existingOTP.Metadata != nil && s.getMetadataValue(*existingOTP.Metadata, "phone") == phone {
			// Check cooldown before resending
			timeSinceLastSent := time.Since(existingOTP.LastSentAt)
			if timeSinceLastSent < s.config.OTP.Cooldown {
				retryAfter := int64(s.config.OTP.Cooldown.Seconds() - timeSinceLastSent.Seconds())
				if retryAfter < 1 {
					retryAfter = 1
				}
				return false, retryAfter, isChange, nil
			}

			// Resend the same OTP
			if err := s.natsPublisher.PublishSMSOTP(ctx, phone, existingOTP.Code, s.config.OTP.SMSSetPhoneTemplate, ""); err != nil {
				return false, 0, isChange, err
			}

			// Update last_sent_at
			s.otpRepo.UpdateLastSentAt(ctx, existingOTP.ID)

			return true, int64(s.config.OTP.Cooldown.Seconds()), isChange, nil
		}
	}

	// No valid OTP exists (expired or different phone) - create new one
	// Rate limit: max 5 OTP requests per 10 minutes
	recentCount, err := s.otpRepo.CountRecentByUserAndType(ctx, userID, otpType, 10*time.Minute)
	if err != nil {
		return false, 0, isChange, err
	}
	if recentCount >= 5 {
		return false, 600, isChange, errutil.NewRateLimitError(ctx, "too many OTP requests, please try again later", 600)
	}

	// Generate new OTP
	code, err := otp.GenerateNumericOTP(6)
	if err != nil {
		return false, 0, isChange, err
	}

	// Create metadata JSON with phone
	metadataBytes, _ := json.Marshal(map[string]string{"phone": phone})
	metadata := string(metadataBytes)

	// Create OTP and invalidate all previous unverified OTPs for this user+type
	now := time.Now()
	otpModel := &models.OTP{
		ID:         uuid.New(),
		UserID:     userID,
		Code:       code,
		Type:       otpType,
		Channel:    "sms",
		Metadata:   &metadata,
		Attempts:   0,
		ExpiresAt:  now.Add(s.config.OTP.Expiry),
		LastSentAt: now,
	}

	if err := s.otpRepo.CreateAndInvalidatePrevious(ctx, otpModel); err != nil {
		return false, 0, isChange, err
	}

	// Send SMS OTP
	if err := s.natsPublisher.PublishSMSOTP(ctx, phone, code, s.config.OTP.SMSSetPhoneTemplate, ""); err != nil {
		return false, 0, isChange, err
	}

	return true, int64(s.config.OTP.Cooldown.Seconds()), isChange, nil
}

// ConfirmSetPhone verifies the OTP and sets the phone number
func (s *UserService) ConfirmSetPhone(ctx context.Context, userID uuid.UUID, phone, code string) (*models.User, error) {
	phone = strings.TrimSpace(phone)
	otpType := "set_phone"

	// Get latest OTP FIRST (without checking code) to track all attempts
	otpModel, err := s.otpRepo.GetLatestByUserAndType(ctx, userID, otpType)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid or expired OTP", nil)
	}

	// Check if already verified
	if otpModel.VerifiedAt != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "OTP already used", nil)
	}

	// Check attempts (max 5) to prevent brute-force
	if otpModel.Attempts >= 5 {
		return nil, errutil.NewInvalidArgumentError(ctx, "too many attempts, please request a new OTP", nil)
	}

	// Increment attempts BEFORE checking code to track all attempts including wrong ones
	if err := s.otpRepo.IncrementAttempts(ctx, otpModel.ID); err != nil {
		return nil, err
	}

	// SECURITY: Use constant-time comparison to prevent timing attacks
	if !auth.ConstantTimeCompare(otpModel.Code, code) {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid or expired OTP", nil)
	}

	// Verify the phone matches what was requested (from metadata)
	storedPhone := ""
	if otpModel.Metadata != nil {
		storedPhone = s.getMetadataValue(*otpModel.Metadata, "phone")
	}
	if storedPhone != phone {
		return nil, errutil.NewInvalidArgumentError(ctx, "phone number does not match the OTP request", nil)
	}

	// Check if phone is still available (might have been taken since OTP was sent)
	existingUser, err := s.userRepo.GetByPhone(ctx, phone)
	if err == nil && existingUser.ID != userID {
		return nil, errutil.NewInvalidArgumentError(ctx, "phone number is no longer available", nil)
	}
	if err != nil && err != errutil.ErrNotFound {
		return nil, err
	}

	// Mark OTP as verified
	if err := s.otpRepo.Verify(ctx, otpModel.ID); err != nil {
		return nil, err
	}

	// Update user's phone (only set after verification)
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	user.Phone = &phone
	user.UpdatedAt = time.Now()

	if err := s.userRepo.Update(ctx, user); err != nil {
		return nil, err
	}

	return s.userRepo.GetByID(ctx, userID)
}

// Password Change (with OTP verification)

// InitiatePasswordChange starts the password change process by sending an OTP
// Returns (sent bool, retryAfterSeconds int64, maskedRecipient string, error)
func (s *UserService) InitiatePasswordChange(ctx context.Context, userID uuid.UUID, channel string) (bool, int64, string, error) {
	// Get user
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return false, 0, "", err
	}

	// Determine recipient based on channel
	var recipient string
	var maskedRecipient string

	if channel == "sms" {
		if user.Phone == nil || *user.Phone == "" {
			return false, 0, "", errutil.NewInvalidArgumentError(ctx, "user has no phone number", map[string]string{"channel": "sms not available"})
		}
		recipient = *user.Phone
		maskedRecipient = maskPhone(recipient)
	} else {
		// Default to email
		channel = "email"
		if user.Email == nil || *user.Email == "" {
			return false, 0, "", errutil.NewInvalidArgumentError(ctx, "user has no email address", map[string]string{"channel": "email not available"})
		}
		recipient = *user.Email
		maskedRecipient = maskEmail(recipient)
	}

	otpType := "password_change"

	// Check for existing valid OTP for this user+type
	existingOTP, err := s.otpRepo.GetLatestByUserAndType(ctx, userID, otpType)
	if err != nil && err != errutil.ErrNotFound {
		return false, 0, "", err
	}

	// If there's a valid unexpired OTP, resend it
	if existingOTP != nil && existingOTP.ExpiresAt.After(time.Now()) && existingOTP.VerifiedAt == nil {
		// Check cooldown before resending
		timeSinceLastSent := time.Since(existingOTP.LastSentAt)
		if timeSinceLastSent < s.config.OTP.Cooldown {
			retryAfter := int64(s.config.OTP.Cooldown.Seconds() - timeSinceLastSent.Seconds())
			if retryAfter < 1 {
				retryAfter = 1
			}
			return false, retryAfter, maskedRecipient, nil
		}

		// Resend the same OTP
		if channel == "sms" {
			if err := s.natsPublisher.PublishSMSOTP(ctx, recipient, existingOTP.Code, s.config.OTP.SMSPasswordChangeTemplate, ""); err != nil {
				return false, 0, "", err
			}
		} else {
			if err := s.natsPublisher.PublishEmailOTP(ctx, recipient, user.Username, existingOTP.Code, s.config.OTP.EmailPasswordChangeTemplate, s.config.OTP.EmailPasswordChangeSubject); err != nil {
				return false, 0, "", err
			}
		}

		// Update last_sent_at
		s.otpRepo.UpdateLastSentAt(ctx, existingOTP.ID)

		return true, int64(s.config.OTP.Cooldown.Seconds()), maskedRecipient, nil
	}

	// No valid OTP exists (expired or none) - create new one
	// Rate limit: max 5 OTP requests per 10 minutes
	recentCount, err := s.otpRepo.CountRecentByUserAndType(ctx, userID, otpType, 10*time.Minute)
	if err != nil {
		return false, 0, "", err
	}
	if recentCount >= 5 {
		return false, 600, maskedRecipient, errutil.NewRateLimitError(ctx, "too many OTP requests, please try again later", 600)
	}

	// Generate new OTP
	code, err := otp.GenerateNumericOTP(6)
	if err != nil {
		return false, 0, "", err
	}

	// Create OTP and invalidate all previous unverified OTPs for this user+type
	now := time.Now()
	otpModel := &models.OTP{
		ID:         uuid.New(),
		UserID:     userID,
		Code:       code,
		Type:       otpType,
		Channel:    channel,
		Attempts:   0,
		ExpiresAt:  now.Add(s.config.OTP.Expiry),
		LastSentAt: now,
	}

	if err := s.otpRepo.CreateAndInvalidatePrevious(ctx, otpModel); err != nil {
		return false, 0, "", err
	}

	// Send OTP
	if channel == "sms" {
		if err := s.natsPublisher.PublishSMSOTP(ctx, recipient, code, s.config.OTP.SMSPasswordChangeTemplate, ""); err != nil {
			return false, 0, "", err
		}
	} else {
		if err := s.natsPublisher.PublishEmailOTP(ctx, recipient, user.Username, code, s.config.OTP.EmailPasswordChangeTemplate, s.config.OTP.EmailPasswordChangeSubject); err != nil {
			return false, 0, "", err
		}
	}

	return true, int64(s.config.OTP.Cooldown.Seconds()), maskedRecipient, nil
}

// ConfirmPasswordChange verifies the OTP and updates the password
func (s *UserService) ConfirmPasswordChange(ctx context.Context, userID uuid.UUID, code, newPassword string) (*models.User, error) {
	// Validate new password strength first
	if err := password.Validate(newPassword, s.getPasswordValidationConfig()); err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, err.Error(), map[string]string{"password": err.Error()})
	}

	otpType := "password_change"

	// Get latest OTP FIRST (without checking code) to track all attempts
	otpModel, err := s.otpRepo.GetLatestByUserAndType(ctx, userID, otpType)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid or expired OTP", nil)
	}

	// Check if already verified
	if otpModel.VerifiedAt != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "OTP already used", nil)
	}

	// Check attempts (max 5) to prevent brute-force
	if otpModel.Attempts >= 5 {
		return nil, errutil.NewInvalidArgumentError(ctx, "too many attempts, please request a new OTP", nil)
	}

	// Increment attempts BEFORE checking code to track all attempts including wrong ones
	if err := s.otpRepo.IncrementAttempts(ctx, otpModel.ID); err != nil {
		return nil, err
	}

	// SECURITY: Use constant-time comparison to prevent timing attacks
	if !auth.ConstantTimeCompare(otpModel.Code, code) {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid or expired OTP", nil)
	}

	// Mark OTP as verified
	if err := s.otpRepo.Verify(ctx, otpModel.ID); err != nil {
		return nil, err
	}

	// Hash new password
	passwordHash, err := password.Hash(newPassword)
	if err != nil {
		return nil, err
	}

	// Update password
	if err := s.userRepo.UpdatePassword(ctx, userID, passwordHash); err != nil {
		return nil, err
	}

	// SECURITY: Invalidate all sessions on password change (except current if we had it)
	// This ensures that any stolen sessions are revoked when user changes password
	_, _ = s.invalidateSessionsForUser(ctx, userID, nil)

	return s.userRepo.GetByID(ctx, userID)
}

// maskEmail masks an email address for display (e.g., "j***@gmail.com")
func maskEmail(email string) string {
	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		return "***"
	}
	local := parts[0]
	domain := parts[1]
	if len(local) <= 1 {
		return local + "***@" + domain
	}
	return string(local[0]) + "***@" + domain
}

// maskPhone masks a phone number for display (e.g., "+1***4567")
func maskPhone(phone string) string {
	if len(phone) <= 4 {
		return "***"
	}
	return phone[:2] + "***" + phone[len(phone)-4:]
}

// getMetadataValue extracts a value from a JSON metadata string
// Simple implementation for common use cases like {"key":"value"}
func (s *UserService) getMetadataValue(metadata, key string) string {
	// Parse JSON properly
	var data map[string]string
	if err := json.Unmarshal([]byte(metadata), &data); err != nil {
		return ""
	}
	return data[key]
}

// ============================================================================
// NEW API IMPLEMENTATIONS
// ============================================================================

// Forgot Password Flow

func (s *UserService) InitiateForgotPassword(ctx context.Context, identifier string) (string, int64, error) {
	// Try to find user by email first, then phone
	var user *models.User
	var channel string
	var err error

	// Check if identifier looks like email or phone
	if strings.Contains(identifier, "@") {
		user, err = s.userRepo.GetByEmail(ctx, identifier)
		channel = "email"
	} else {
		user, err = s.userRepo.GetByPhone(ctx, identifier)
		channel = "sms"
	}

	if err != nil {
		// Don't reveal if user exists - return generic success
		return maskContact(identifier), 0, nil
	}

	// Check if user has a password (can't reset if no password set)
	if user.PasswordHash == nil {
		return maskContact(identifier), 0, nil
	}

	otpType := "password_reset"

	// Check for existing valid OTP for this user+type
	existingOTP, _ := s.otpRepo.GetLatestByUserAndType(ctx, user.ID, otpType)

	// If there's a valid unexpired OTP, resend it
	if existingOTP != nil && existingOTP.ExpiresAt.After(time.Now()) && existingOTP.VerifiedAt == nil {
		// Check cooldown before resending
		timeSinceLastSent := time.Since(existingOTP.LastSentAt)
		if timeSinceLastSent < s.config.OTP.Cooldown {
			retryAfter := int64(s.config.OTP.Cooldown.Seconds() - timeSinceLastSent.Seconds())
			if retryAfter < 1 {
				retryAfter = 1
			}
			return maskContact(identifier), retryAfter, nil
		}

		// Resend the same OTP
		if channel == "email" && user.Email != nil {
			userName := user.Username
			if user.FirstName != nil {
				userName = *user.FirstName
			}
			s.natsPublisher.PublishEmailOTP(ctx, *user.Email, userName, existingOTP.Code,
				s.config.OTP.EmailPasswordChangeTemplate, s.config.OTP.EmailPasswordChangeSubject)
		} else if channel == "sms" && user.Phone != nil {
			s.natsPublisher.PublishSMSOTP(ctx, *user.Phone, existingOTP.Code, s.config.OTP.SMSPasswordChangeTemplate, "")
		}

		// Update last_sent_at
		s.otpRepo.UpdateLastSentAt(ctx, existingOTP.ID)

		return maskContact(identifier), 0, nil
	}

	// No valid OTP exists (expired or none) - create new one
	// Rate limit: max 5 OTP requests per 10 minutes
	recentCount, err := s.otpRepo.CountRecentByUserAndType(ctx, user.ID, otpType, 10*time.Minute)
	if err != nil {
		return maskContact(identifier), 0, nil // Don't reveal rate limit errors
	}
	if recentCount >= 5 {
		return maskContact(identifier), 600, nil // Silent rate limit
	}

	// Generate OTP
	code, _ := otp.GenerateNumericOTP(6)
	expiresAt := time.Now().Add(s.config.OTP.Expiry)

	// Create OTP and invalidate all previous unverified OTPs for this user+type
	otpRecord := &models.OTP{
		ID:         uuid.New(),
		UserID:     user.ID,
		Code:       code,
		Type:       otpType,
		Channel:    channel,
		ExpiresAt:  expiresAt,
		LastSentAt: time.Now(),
		CreatedAt:  time.Now(),
	}

	if err := s.otpRepo.CreateAndInvalidatePrevious(ctx, otpRecord); err != nil {
		return "", 0, err
	}

	// Send OTP
	if channel == "email" && user.Email != nil {
		userName := user.Username
		if user.FirstName != nil {
			userName = *user.FirstName
		}
		s.natsPublisher.PublishEmailOTP(ctx, *user.Email, userName, code,
			s.config.OTP.EmailPasswordChangeTemplate, s.config.OTP.EmailPasswordChangeSubject)
	} else if channel == "sms" && user.Phone != nil {
		s.natsPublisher.PublishSMSOTP(ctx, *user.Phone, code, s.config.OTP.SMSPasswordChangeTemplate, "")
	}

	return maskContact(identifier), 0, nil
}

func (s *UserService) ConfirmForgotPassword(ctx context.Context, identifier, code, newPassword string) error {
	// Find user
	var user *models.User
	var err error

	if strings.Contains(identifier, "@") {
		user, err = s.userRepo.GetByEmail(ctx, identifier)
	} else {
		user, err = s.userRepo.GetByPhone(ctx, identifier)
	}

	if err != nil {
		return errutil.ErrInvalidArgument
	}

	// Get latest OTP FIRST (without checking code) to track all attempts
	otpRecord, err := s.otpRepo.GetLatestByUserAndType(ctx, user.ID, "password_reset")
	if err != nil {
		return errutil.ErrInvalidArgument
	}

	if otpRecord.VerifiedAt != nil {
		return errutil.ErrInvalidArgument
	}

	if time.Now().After(otpRecord.ExpiresAt) {
		return errutil.ErrInvalidArgument
	}

	// Check attempts (max 5) to prevent brute-force
	if otpRecord.Attempts >= 5 {
		return errutil.NewInvalidArgumentError(ctx, "too many attempts, please request a new OTP", nil)
	}

	// Increment attempts BEFORE checking code to track all attempts including wrong ones
	if err := s.otpRepo.IncrementAttempts(ctx, otpRecord.ID); err != nil {
		return err
	}

	// SECURITY: Use constant-time comparison to prevent timing attacks
	if !auth.ConstantTimeCompare(otpRecord.Code, code) {
		return errutil.ErrUnauthenticated
	}

	// Validate new password strength
	if err := password.Validate(newPassword, s.getPasswordValidationConfig()); err != nil {
		return errutil.NewInvalidArgumentError(ctx, err.Error(), map[string]string{"password": err.Error()})
	}

	// Hash new password
	passwordHash, err := password.Hash(newPassword)
	if err != nil {
		return err
	}

	// Update password
	if err := s.userRepo.UpdatePassword(ctx, user.ID, passwordHash); err != nil {
		return err
	}

	// Mark OTP as verified
	s.otpRepo.Verify(ctx, otpRecord.ID)

	// Optionally revoke all sessions for security
	_, _ = s.invalidateSessionsForUser(ctx, user.ID, nil)

	return nil
}

// GetMe returns the current authenticated user
func (s *UserService) GetMe(ctx context.Context, userID uuid.UUID) (*models.User, error) {
	return s.userRepo.GetByID(ctx, userID)
}

// GetUserByUsername returns a user by username
func (s *UserService) GetUserByUsername(ctx context.Context, usernameStr string) (*models.User, error) {
	return s.userRepo.GetByUsername(ctx, usernameStr)
}

// GetUserByUsernameWithBlockCheck returns a user by username with block check
// If requesterID is nil (anonymous/public request), no block check is performed
func (s *UserService) GetUserByUsernameWithBlockCheck(ctx context.Context, usernameStr string, requesterID *uuid.UUID) (*models.User, error) {
	user, err := s.userRepo.GetByUsername(ctx, usernameStr)
	if err != nil {
		return nil, err
	}

	// If requester is the same as target, skip block check
	if requesterID != nil && *requesterID == user.ID {
		return user, nil
	}

	// Check blocks if requester is authenticated
	if requesterID != nil {
		blocked, err := s.blockRepo.IsBlockedEither(ctx, *requesterID, user.ID)
		if err != nil {
			return nil, err
		}
		if blocked {
			return nil, errutil.NewPermissionDeniedError(ctx, "user not found", nil) // Don't reveal blocking
		}
	}

	return user, nil
}

// SearchUsers searches for users by query string
// Uses improved search method with full-text search and trigram indexes for better performance
func (s *UserService) SearchUsers(ctx context.Context, query string, limit, offset int) ([]*models.User, int64, error) {
	if len(query) < 2 {
		return nil, 0, errutil.ErrInvalidArgument
	}
	// Use improved search method if available, fallback to basic search
	users, total, err := s.userRepo.SearchImproved(ctx, query, limit, offset)
	if err != nil {
		// Fallback to basic search if improved method fails
		return s.userRepo.Search(ctx, query, limit, offset)
	}
	return users, total, err
}

// SearchUsersWithBlockFilter searches for users and filters out blocked users
// If requesterID is nil (anonymous/public request), no block filtering is performed
// Uses improved search method with full-text search for better performance
// OPTIMIZED: Uses batch block checking instead of N+1 queries
func (s *UserService) SearchUsersWithBlockFilter(ctx context.Context, query string, requesterID *uuid.UUID, limit, offset int) ([]*models.User, int64, error) {
	if len(query) < 2 {
		return nil, 0, errutil.ErrInvalidArgument
	}

	// Use improved search method if available, fallback to basic search
	users, total, err := s.userRepo.SearchImproved(ctx, query, limit, offset)
	if err != nil {
		// Fallback to basic search if improved method fails
		users, total, err = s.userRepo.Search(ctx, query, limit, offset)
	}
	if err != nil {
		return nil, 0, err
	}

	// If no requester (public), return all results
	if requesterID == nil {
		return users, total, nil
	}

	// Collect user IDs for batch block check (excluding self)
	var targetIDs []uuid.UUID
	for _, user := range users {
		if user.ID != *requesterID {
			targetIDs = append(targetIDs, user.ID)
		}
	}

	// OPTIMIZED: Single batch query instead of N queries
	blockedMap, err := s.blockRepo.GetBlockedUserIDs(ctx, *requesterID, targetIDs)
	if err != nil {
		// If batch check fails, return unfiltered results rather than failing entirely
		return users, total, nil
	}

	// Filter out blocked users using the map
	filtered := make([]*models.User, 0, len(users))
	for _, user := range users {
		// Always include self
		if user.ID == *requesterID {
			filtered = append(filtered, user)
			continue
		}

		// Skip if blocked
		if !blockedMap[user.ID] {
			filtered = append(filtered, user)
		}
	}

	// Adjust total count (approximate - blocked users removed from current page)
	blockedCount := int64(len(users) - len(filtered))
	adjustedTotal := total - blockedCount
	if adjustedTotal < 0 {
		adjustedTotal = 0
	}

	return filtered, adjustedTotal, nil
}

// Availability Checks

func (s *UserService) CheckUsernameAvailability(ctx context.Context, usernameStr string) (bool, string, error) {
	// Validate format first (simple validation)
	if len(usernameStr) < 3 || len(usernameStr) > 30 {
		return false, "username must be between 3 and 30 characters", nil
	}

	// Check for valid characters (alphanumeric, underscore, dot)
	for _, c := range usernameStr {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.') {
			return false, "username can only contain letters, numbers, underscores, and dots", nil
		}
	}

	exists, err := s.userRepo.ExistsUsername(ctx, usernameStr)
	if err != nil {
		return false, "", err
	}

	if exists {
		return false, "username already taken", nil
	}

	return true, "available", nil
}

func (s *UserService) CheckEmailAvailability(ctx context.Context, email string) (bool, string, error) {
	// Normalize and validate email
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") || !strings.Contains(email, ".") {
		return false, "invalid email format", nil
	}

	exists, err := s.userRepo.ExistsEmail(ctx, email)
	if err != nil {
		return false, "", err
	}

	if exists {
		return false, "email already in use", nil
	}

	return true, "available", nil
}

func (s *UserService) CheckPhoneAvailability(ctx context.Context, phone string) (bool, string, error) {
	// Basic phone validation
	if len(phone) < 10 {
		return false, "invalid phone format", nil
	}

	exists, err := s.userRepo.ExistsPhone(ctx, phone)
	if err != nil {
		return false, "", err
	}

	if exists {
		return false, "phone already in use", nil
	}

	return true, "available", nil
}

// Session Management

func (s *UserService) RevokeAllSessions(ctx context.Context, userID uuid.UUID, excludeCurrent bool, currentSessionID *uuid.UUID) (int64, error) {
	var excludeID *uuid.UUID
	if excludeCurrent && currentSessionID != nil {
		excludeID = currentSessionID
	}
	return s.invalidateSessionsForUser(ctx, userID, excludeID)
}

// Block/Unblock Users

func (s *UserService) BlockUser(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	// Can't block yourself
	if blockerID == blockedID {
		return errutil.ErrInvalidArgument
	}

	// Check if user exists
	_, err := s.userRepo.GetByID(ctx, blockedID)
	if err != nil {
		return err
	}

	if s.blockPolicy != nil {
		allowed, _, message, err := s.blockPolicy.CanBlockUsers(ctx, blockerID, blockedID)
		if err != nil {
			return err
		}
		if !allowed {
			if strings.TrimSpace(message) == "" {
				message = "cannot block this user while an active booking is in progress"
			}
			return connect.NewError(connect.CodeFailedPrecondition, errors.New(message))
		}
	}

	// Create block
	if err := s.blockRepo.Create(ctx, blockerID, blockedID); err != nil {
		return err
	}

	// Also unfollow if following
	_, _ = s.followRepo.Delete(ctx, blockerID, blockedID)
	_, _ = s.followRepo.Delete(ctx, blockedID, blockerID)
	s.invalidatePresenceUsers(ctx, blockerID, blockedID)

	return nil
}

func (s *UserService) UnblockUser(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	if err := s.blockRepo.Delete(ctx, blockerID, blockedID); err != nil {
		return err
	}
	s.invalidatePresenceUsers(ctx, blockerID, blockedID)
	return nil
}

func (s *UserService) GetBlockedUsers(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, int64, error) {
	users, err := s.blockRepo.GetBlockedUsers(ctx, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	count, err := s.blockRepo.CountBlocked(ctx, userID)
	return users, count, err
}

func (s *UserService) IsBlocked(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	return s.blockRepo.IsBlocked(ctx, blockerID, blockedID)
}

func (s *UserService) IsBlockedEither(ctx context.Context, requesterID, targetID uuid.UUID) (bool, error) {
	return s.blockRepo.IsBlockedEither(ctx, requesterID, targetID)
}

func (s *UserService) GetBlockedMap(ctx context.Context, requesterID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	return s.blockRepo.GetBlockedUserIDs(ctx, requesterID, targetIDs)
}

// Admin Operations

func (s *UserService) UpdateUserRole(ctx context.Context, targetUserID uuid.UUID, newRole string) (*models.User, error) {
	if !models.IsValidRole(newRole) {
		return nil, errutil.ErrInvalidArgument
	}

	if err := s.userRepo.UpdateRole(ctx, targetUserID, newRole); err != nil {
		return nil, err
	}

	return s.userRepo.GetByID(ctx, targetUserID)
}

func (s *UserService) invalidatePresenceUsers(ctx context.Context, userIDs ...uuid.UUID) {
	if s.presenceHooks == nil {
		return
	}
	s.presenceHooks.InvalidateUsers(ctx, userIDs...)
}

func (s *UserService) BanUser(ctx context.Context, targetUserID, bannedBy uuid.UUID, reason string, until *time.Time) (*models.User, error) {
	// Get target user
	targetUser, err := s.userRepo.GetByID(ctx, targetUserID)
	if err != nil {
		return nil, err
	}

	// Can't ban admins or super_admins
	if targetUser.Role == models.RoleAdmin || targetUser.Role == models.RoleSuperAdmin {
		return nil, errutil.ErrPermissionDenied
	}

	if err := s.userRepo.Ban(ctx, targetUserID, bannedBy, reason, until); err != nil {
		return nil, err
	}

	// Revoke all sessions (DB + Redis)
	_, _ = s.invalidateSessionsForUser(ctx, targetUserID, nil)

	return s.userRepo.GetByID(ctx, targetUserID)
}

func (s *UserService) UnbanUser(ctx context.Context, targetUserID uuid.UUID) (*models.User, error) {
	if err := s.userRepo.Unban(ctx, targetUserID); err != nil {
		return nil, err
	}
	return s.userRepo.GetByID(ctx, targetUserID)
}

func (s *UserService) GetUsersByRole(ctx context.Context, role string, limit, offset int) ([]*models.User, int64, error) {
	if !models.IsValidRole(role) {
		return nil, 0, errutil.ErrInvalidArgument
	}
	return s.userRepo.GetByRole(ctx, role, limit, offset)
}

func (s *UserService) ListUsersForStaff(ctx context.Context, query, role string, banned, deletionPending *bool, limit, offset int) ([]*models.User, int64, error) {
	if role != "" && !models.IsValidRole(role) {
		return nil, 0, errutil.ErrInvalidArgument
	}
	return s.userRepo.ListForStaff(ctx, query, role, banned, deletionPending, limit, offset)
}

func (s *UserService) StatsForStaff(ctx context.Context) (totalUsers, newUsers24h, bannedUsers int64, err error) {
	return s.userRepo.StatsForStaff(ctx, time.Now().Add(-24*time.Hour))
}

// Account Management

func (s *UserService) UnlinkGoogleAccount(ctx context.Context, userID uuid.UUID) (*models.User, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Check if user has Google linked
	if user.GoogleID == nil {
		return nil, errutil.ErrInvalidArgument
	}

	// Make sure user has another way to login (email+password or phone)
	hasPassword := user.PasswordHash != nil && *user.PasswordHash != ""
	hasPhone := user.Phone != nil && *user.Phone != ""

	if !hasPassword && !hasPhone {
		return nil, errutil.ErrInvalidArgument // Can't unlink if no other auth method
	}

	if err := s.userRepo.UnlinkGoogle(ctx, userID); err != nil {
		return nil, err
	}

	return s.userRepo.GetByID(ctx, userID)
}

func (s *UserService) RequestAccountDeletion(ctx context.Context, userID uuid.UUID) (time.Time, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return time.Time{}, err
	}

	if user.DeletionPending {
		if user.DeletionScheduledAt != nil {
			return *user.DeletionScheduledAt, nil
		}
	}

	deletionTime := time.Now().Add(30 * 24 * time.Hour)
	if err := s.userRepo.SetDeletionPending(ctx, user.ID, deletionTime); err != nil {
		return time.Time{}, err
	}
	job, err := s.userRepo.GetDeletionJobByUser(ctx, user.ID)
	if err != nil {
		return time.Time{}, err
	}

	// Revoke all existing sessions so normal app access stops immediately.
	_, _ = s.invalidateSessionsForUser(ctx, userID, nil)
	_ = s.publishAccountDeletionLifecycleEvent(ctx, AccountDeletionEventScheduled, user.ID, job.ID, "", map[string]any{
		"deletion_scheduled_at": deletionTime.UTC().Format(time.RFC3339Nano),
	})

	return deletionTime, nil
}

func (s *UserService) ConfirmAccountDeletion(ctx context.Context, userID uuid.UUID, code string) (time.Time, error) {
	return s.RequestAccountDeletion(ctx, userID)
}

func (s *UserService) CancelAccountDeletion(ctx context.Context, userID uuid.UUID) error {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return err
	}

	if !user.DeletionPending {
		return errutil.ErrInvalidArgument
	}

	if user.DeletionScheduledAt != nil && !time.Now().Before(*user.DeletionScheduledAt) {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("account deletion can no longer be cancelled"))
	}

	job, err := s.userRepo.GetDeletionJobByUser(ctx, userID)
	if err != nil {
		return err
	}
	if err := s.userRepo.CancelDeletion(ctx, userID); err != nil {
		return err
	}
	_ = s.publishAccountDeletionLifecycleEvent(ctx, AccountDeletionEventCancelled, userID, job.ID, "", nil)
	return nil
}

func (s *UserService) ProcessDueAccountDeletionJobs(ctx context.Context, limit int) error {
	jobs, err := s.userRepo.ListDueDeletionJobs(ctx, time.Now().UTC(), limit)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := s.processDueAccountDeletionJob(ctx, job); err != nil {
			_ = s.userRepo.MarkDeletionTaskFailed(ctx, job.ID, accountDeletionUserTaskName, err.Error())
		}
	}
	return nil
}

func (s *UserService) processDueAccountDeletionJob(ctx context.Context, job *models.AccountDeletionJob) error {
	if err := s.userRepo.MarkDeletionJobPurgeRequested(ctx, job.ID); err != nil {
		return err
	}
	if err := s.userRepo.MarkDeletionTaskRunning(ctx, job.ID, accountDeletionUserTaskName); err != nil {
		return err
	}
	if err := s.purgeAccountDeletionMediaObjects(ctx, job.UserID); err != nil {
		return err
	}
	if err := s.userRepo.PurgeUserLocalData(ctx, job.UserID); err != nil {
		return err
	}
	if err := s.purgeProviderAccountData(ctx, job.UserID); err != nil {
		return err
	}
	if err := s.userRepo.MarkDeletionTaskCompleted(ctx, job.ID, accountDeletionUserTaskName); err != nil {
		return err
	}
	_ = s.publishAccountDeletionLifecycleEvent(ctx, AccountDeletionEventPurge, job.UserID, job.ID, "", map[string]any{
		"deletion_scheduled_at": job.ScheduledAt.UTC().Format(time.RFC3339Nano),
		"purge_requested_at":    time.Now().UTC().Format(time.RFC3339Nano),
	})
	return s.finalizeDeletionJobIfReady(ctx, job.ID)
}

func (s *UserService) HandleAccountDeletionCleanupCompleted(ctx context.Context, userID, jobID uuid.UUID, serviceName string) error {
	if strings.TrimSpace(serviceName) == "" {
		return errutil.ErrInvalidArgument
	}
	job, err := s.userRepo.GetDeletionJobByUser(ctx, userID)
	if err != nil {
		return err
	}
	if job.ID != jobID {
		return errutil.ErrInvalidArgument
	}
	if err := s.userRepo.MarkDeletionTaskCompleted(ctx, jobID, serviceName); err != nil {
		return err
	}
	return s.finalizeDeletionJobIfReady(ctx, jobID)
}

func (s *UserService) finalizeDeletionJobIfReady(ctx context.Context, jobID uuid.UUID) error {
	ready, err := s.userRepo.AllDeletionTasksCompleted(ctx, jobID)
	if err != nil {
		return err
	}
	if !ready {
		return nil
	}
	return s.userRepo.FinalizeDeletionJob(ctx, jobID)
}

func (s *UserService) publishAccountDeletionLifecycleEvent(ctx context.Context, eventType string, userID, jobID uuid.UUID, serviceName string, extra map[string]any) error {
	if s.natsPublisher == nil {
		return nil
	}
	eventID := uuid.NewString()
	aggregateKey := "account_deletion:" + jobID.String()
	data := map[string]any{
		"event_id":        eventID,
		"aggregate_key":   aggregateKey,
		"user_id":         userID.String(),
		"deletion_job_id": jobID.String(),
		"occurred_at":     time.Now().UTC().Format(time.RFC3339Nano),
	}
	if serviceName != "" {
		data["service_name"] = serviceName
	}
	for key, value := range extra {
		data[key] = value
	}
	return s.natsPublisher.PublishAccountDeletionEvent(ctx, eventType, eventID, aggregateKey, data)
}

func (s *UserService) purgeAccountDeletionMediaObjects(ctx context.Context, userID uuid.UUID) error {
	if s.s3Client == nil {
		return nil
	}
	bucket := strings.TrimSpace(s.config.Media.BucketName)
	if bucket == "" {
		return nil
	}
	mediaURLs, err := s.userRepo.ListAccountDeletionMediaURLs(ctx, userID)
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(mediaURLs))
	for _, mediaURL := range mediaURLs {
		key, ok := s.accountDeletionMediaObjectKey(userID, mediaURL)
		if !ok {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		if _, err := s.s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
			Bucket: aws.String(bucket),
			Key:    aws.String(key),
		}); err != nil && !isObjectNotFoundError(err) {
			return fmt.Errorf("delete account media object %q: %w", key, err)
		}
	}
	return nil
}

func (s *UserService) accountDeletionMediaObjectKey(userID uuid.UUID, rawURL string) (string, bool) {
	key := s.mediaObjectKeyFromURL(rawURL)
	if key == "" {
		key = strings.TrimPrefix(strings.TrimSpace(rawURL), "/")
	}
	avatarPrefix := "avatars/" + userID.String() + "/"
	switch {
	case strings.HasPrefix(key, avatarPrefix):
		return key, true
	case strings.HasPrefix(key, "support/tickets/"):
		return key, true
	default:
		return "", false
	}
}

func (s *UserService) mediaObjectKeyFromURL(rawURL string) string {
	parsed, err := neturl.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	cleanPath := strings.TrimPrefix(path.Clean(parsed.Path), "/")
	if cleanPath == "." {
		return ""
	}
	switch {
	case host == normalizeConfiguredHost(s.config.Media.CDNDomain):
		return cleanPath
	case host == normalizeConfiguredHost(s.config.Storage.Endpoint):
		bucket := strings.TrimSpace(s.config.Media.BucketName)
		if bucket != "" && strings.HasPrefix(cleanPath, bucket+"/") {
			return strings.TrimPrefix(cleanPath, bucket+"/")
		}
	case host == s.defaultMediaBucketHost():
		return cleanPath
	}
	return ""
}

func isObjectNotFoundError(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "404", "NoSuchKey", "NotFound":
			return true
		}
	}
	return false
}

// Helper function to mask contact info
func maskContact(contact string) string {
	if strings.Contains(contact, "@") {
		// Email masking: j***@example.com
		parts := strings.Split(contact, "@")
		if len(parts) != 2 || len(parts[0]) == 0 {
			return contact
		}
		masked := string(parts[0][0]) + "***@" + parts[1]
		return masked
	}
	// Phone masking: +1***456
	if len(contact) < 6 {
		return contact
	}
	return contact[:3] + "***" + contact[len(contact)-3:]
}

// Support Ticket Uploads

var allowedSupportImageContentTypes = map[string]bool{
	"image/gif":  true,
	"image/heic": true,
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

var allowedSupportVideoContentTypes = map[string]bool{
	"video/mp4":       true,
	"video/quicktime": true,
	"video/webm":      true,
	"video/x-msvideo": true,
}

const (
	maxSupportAttachmentCount    = 3
	maxSupportAttachmentFileSize = 100 * 1024 * 1024
	supportUploadSessionTTL      = 24 * time.Hour
)

func (s *UserService) InitiateSupportAttachmentUpload(
	ctx context.Context,
	userID uuid.UUID,
	filename string,
	fileSize int64,
	contentType string,
	mediaKind string,
) (uploadID, uploadURL string, headers map[string]string, expiresAt int64, err error) {
	if s.supportUploadCache == nil {
		return "", "", nil, 0, errutil.NewInternalError(ctx, "support upload cache not configured")
	}
	if s.presignClient == nil {
		return "", "", nil, 0, errutil.NewInternalError(ctx, "support media upload unavailable")
	}

	filename = sanitizeUploadFilename(filename)
	contentType = strings.ToLower(strings.TrimSpace(contentType))
	mediaKind = normalizeSupportMediaKind(mediaKind)
	if filename == "" {
		return "", "", nil, 0, errutil.NewInvalidArgumentError(ctx, "filename is required", map[string]string{"filename": "cannot be empty"})
	}
	if contentType == "" {
		return "", "", nil, 0, errutil.NewInvalidArgumentError(ctx, "content type is required", map[string]string{"contentType": "cannot be empty"})
	}
	if !isValidSupportMediaKind(mediaKind) {
		return "", "", nil, 0, errutil.NewInvalidArgumentError(ctx, "invalid media kind", map[string]string{"mediaKind": "must be image or video"})
	}
	if fileSize <= 0 || fileSize > maxSupportAttachmentFileSize {
		return "", "", nil, 0, errutil.NewInvalidArgumentError(ctx, "invalid file size, max 100MB allowed", map[string]string{"fileSize": "must be between 1 byte and 100MB"})
	}
	if !isAllowedSupportContentType(mediaKind, contentType) {
		return "", "", nil, 0, errutil.NewInvalidArgumentError(ctx, "invalid content type", map[string]string{"contentType": "unsupported for this media kind"})
	}

	mediaBucket := strings.TrimSpace(s.config.Media.BucketName)
	if mediaBucket == "" {
		return "", "", nil, 0, errutil.NewInternalError(ctx, "media bucket is not configured")
	}

	uploadID = uuid.NewString()
	now := time.Now().UTC()
	key := fmt.Sprintf(
		"support/tickets/%04d/%02d/%s%s",
		now.Year(),
		int(now.Month()),
		uploadID,
		supportAttachmentExtension(filename, contentType),
	)
	req, err := s.presignClient.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(mediaBucket),
		Key:           aws.String(key),
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(fileSize),
	}, s3.WithPresignExpires(15*time.Minute))
	if err != nil {
		return "", "", nil, 0, err
	}

	session := &models.SupportAttachmentUploadSession{
		UploadID:    uploadID,
		UserID:      userID.String(),
		S3Key:       key,
		S3Bucket:    mediaBucket,
		ContentType: contentType,
		MediaKind:   mediaKind,
		Filename:    filename,
		FileSize:    fileSize,
	}
	if err := s.supportUploadCache.Set(ctx, session, supportUploadSessionTTL); err != nil {
		return "", "", nil, 0, errutil.NewInternalError(ctx, "failed to store upload session")
	}

	headers = make(map[string]string)
	for k, v := range req.SignedHeader {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}
	return uploadID, req.URL, headers, time.Now().Add(15 * time.Minute).Unix(), nil
}

func (s *UserService) ConfirmSupportAttachmentUpload(
	ctx context.Context,
	userID uuid.UUID,
	uploadID string,
	etag string,
) (*models.SupportAttachmentPayload, error) {
	if s.supportUploadCache == nil {
		return nil, errutil.NewInternalError(ctx, "support upload cache not configured")
	}
	if s.s3Client == nil {
		return nil, errutil.NewInternalError(ctx, "support media upload unavailable")
	}

	uploadID = strings.TrimSpace(uploadID)
	etag = strings.TrimSpace(etag)
	if uploadID == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "upload_id is required", map[string]string{"uploadId": "cannot be empty"})
	}
	if etag == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "etag is required", map[string]string{"etag": "cannot be empty"})
	}

	session, err := s.supportUploadCache.Get(ctx, uploadID)
	if err != nil {
		if errors.Is(err, errutil.ErrNotFound) {
			return nil, errutil.NewInvalidArgumentError(ctx, "upload session expired or not found", map[string]string{"uploadId": "session not found"})
		}
		return nil, err
	}
	if session.UserID != userID.String() {
		return nil, errutil.NewPermissionDeniedError(ctx, "upload does not belong to this user", map[string]string{"uploadId": "ownership mismatch"})
	}

	head, err := s.s3Client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(session.S3Bucket),
		Key:    aws.String(session.S3Key),
	})
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "failed to verify upload", map[string]string{"uploadId": "object not found or inaccessible"})
	}
	if head.ETag != nil && normalizeETag(*head.ETag) != normalizeETag(etag) {
		return nil, errutil.NewInvalidArgumentError(ctx, "etag mismatch", map[string]string{"etag": "uploaded object does not match"})
	}

	mediaURL := s.buildMediaObjectURL(session.S3Key)
	if mediaURL == "" {
		return nil, errutil.NewInternalError(ctx, "failed to build support attachment URL")
	}

	confirmedAttachment := &models.ConfirmedSupportAttachment{
		UserID:      userID.String(),
		MediaURL:    mediaURL,
		MediaKind:   session.MediaKind,
		ContentType: session.ContentType,
		Filename:    session.Filename,
		FileSize:    session.FileSize,
	}
	if err := s.supportUploadCache.SetConfirmedAttachment(ctx, confirmedAttachment, supportUploadSessionTTL); err != nil {
		return nil, errutil.NewInternalError(ctx, "failed to store confirmed attachment")
	}
	_ = s.supportUploadCache.Delete(ctx, uploadID)

	return &models.SupportAttachmentPayload{
		MediaURL:    mediaURL,
		MediaKind:   session.MediaKind,
		ContentType: session.ContentType,
		Filename:    session.Filename,
		FileSize:    session.FileSize,
	}, nil
}

func (s *UserService) CreateSupportTicket(
	ctx context.Context,
	userID uuid.UUID,
	title string,
	description string,
	attachments []*models.SupportAttachmentPayload,
	appVersion string,
	platform string,
	locale string,
	entryPoint string,
) (*models.SupportTicket, error) {
	if s.supportTicketRepo == nil {
		return nil, errutil.NewInternalError(ctx, "support ticket repository not configured")
	}

	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	if title == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "title is required", map[string]string{"title": "cannot be empty"})
	}
	if len(title) > 200 {
		return nil, errutil.NewInvalidArgumentError(ctx, "title is too long", map[string]string{"title": "must be 200 characters or fewer"})
	}
	if description == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "description is required", map[string]string{"description": "cannot be empty"})
	}
	appVersion = strings.TrimSpace(appVersion)
	platform = strings.TrimSpace(platform)
	locale = strings.TrimSpace(locale)
	entryPoint = strings.TrimSpace(entryPoint)
	if len(appVersion) > 50 {
		return nil, errutil.NewInvalidArgumentError(ctx, "app_version is too long", map[string]string{"appVersion": "must be 50 characters or fewer"})
	}
	if len(platform) > 20 {
		return nil, errutil.NewInvalidArgumentError(ctx, "platform is too long", map[string]string{"platform": "must be 20 characters or fewer"})
	}
	if len(locale) > 20 {
		return nil, errutil.NewInvalidArgumentError(ctx, "locale is too long", map[string]string{"locale": "must be 20 characters or fewer"})
	}
	if len(entryPoint) > 100 {
		return nil, errutil.NewInvalidArgumentError(ctx, "entry_point is too long", map[string]string{"entryPoint": "must be 100 characters or fewer"})
	}

	attachments, err := s.normalizeAndValidateSupportAttachments(ctx, userID, attachments)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	ticket := &models.SupportTicket{
		ID:          uuid.New(),
		UserID:      userID,
		Title:       title,
		Description: description,
		Status:      models.SupportTicketStatusOpen,
		AppVersion:  nullableTrimmedString(appVersion),
		Platform:    nullableTrimmedString(platform),
		Locale:      nullableTrimmedString(localeutil.Normalize(locale, "")),
		EntryPoint:  nullableTrimmedString(entryPoint),
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	rows := make([]*models.SupportTicketAttachment, 0, len(attachments))
	for i, attachment := range attachments {
		rows = append(rows, &models.SupportTicketAttachment{
			ID:               uuid.New(),
			TicketID:         ticket.ID,
			SortOrder:        i,
			MediaURL:         attachment.MediaURL,
			MediaKind:        attachment.MediaKind,
			ContentType:      attachment.ContentType,
			OriginalFilename: attachment.Filename,
			FileSize:         attachment.FileSize,
			CreatedAt:        now,
		})
	}

	if err := s.supportTicketRepo.Create(ctx, ticket, rows); err != nil {
		return nil, err
	}
	if s.supportUploadCache != nil {
		for _, attachment := range attachments {
			_ = s.supportUploadCache.DeleteConfirmedAttachment(ctx, attachment.MediaURL)
		}
	}
	return ticket, nil
}

func (s *UserService) normalizeAndValidateSupportAttachments(
	ctx context.Context,
	userID uuid.UUID,
	attachments []*models.SupportAttachmentPayload,
) ([]*models.SupportAttachmentPayload, error) {
	if len(attachments) > maxSupportAttachmentCount {
		return nil, errutil.NewInvalidArgumentError(ctx, "too many attachments", map[string]string{"attachments": "maximum 3 attachments allowed"})
	}
	if len(attachments) > 0 && s.supportUploadCache == nil {
		return nil, errutil.NewInternalError(ctx, "support upload cache not configured")
	}

	seen := make(map[string]struct{}, len(attachments))
	out := make([]*models.SupportAttachmentPayload, 0, len(attachments))
	for _, attachment := range attachments {
		if attachment == nil {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment is required", map[string]string{"attachments": "attachment cannot be null"})
		}
		mediaURL := strings.TrimSpace(attachment.MediaURL)
		contentType := strings.ToLower(strings.TrimSpace(attachment.ContentType))
		filename := sanitizeUploadFilename(attachment.Filename)
		mediaKind := normalizeSupportMediaKind(attachment.MediaKind)

		if mediaURL == "" {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment media_url is required", map[string]string{"attachments": "media_url cannot be empty"})
		}
		if filename == "" {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment filename is required", map[string]string{"attachments": "filename cannot be empty"})
		}
		if !isValidSupportMediaKind(mediaKind) {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment media_kind is invalid", map[string]string{"attachments": "media_kind must be image or video"})
		}
		if !isAllowedSupportContentType(mediaKind, contentType) {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment content_type is invalid", map[string]string{"attachments": "unsupported content_type"})
		}
		if attachment.FileSize <= 0 || attachment.FileSize > maxSupportAttachmentFileSize {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment file_size is invalid", map[string]string{"attachments": "file_size must be between 1 byte and 100MB"})
		}
		if err := s.validateSupportAttachmentURL(ctx, mediaURL); err != nil {
			return nil, err
		}
		if _, ok := seen[mediaURL]; ok {
			return nil, errutil.NewInvalidArgumentError(ctx, "duplicate attachments are not allowed", map[string]string{"attachments": "duplicate media_url is not allowed"})
		}
		confirmedAttachment, err := s.supportUploadCache.GetConfirmedAttachment(ctx, mediaURL)
		if err != nil {
			if errors.Is(err, errutil.ErrNotFound) {
				return nil, errutil.NewInvalidArgumentError(ctx, "attachment was not confirmed", map[string]string{"attachments": "media_url must be confirmed before ticket creation"})
			}
			return nil, err
		}
		if confirmedAttachment.UserID != userID.String() {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment was not confirmed", map[string]string{"attachments": "media_url is not available for this user"})
		}
		if confirmedAttachment.MediaKind != mediaKind ||
			confirmedAttachment.ContentType != contentType ||
			confirmedAttachment.Filename != filename ||
			confirmedAttachment.FileSize != attachment.FileSize {
			return nil, errutil.NewInvalidArgumentError(ctx, "attachment metadata mismatch", map[string]string{"attachments": "attachment metadata does not match confirmed upload"})
		}
		seen[mediaURL] = struct{}{}

		out = append(out, &models.SupportAttachmentPayload{
			MediaURL:    confirmedAttachment.MediaURL,
			MediaKind:   confirmedAttachment.MediaKind,
			ContentType: confirmedAttachment.ContentType,
			Filename:    confirmedAttachment.Filename,
			FileSize:    confirmedAttachment.FileSize,
		})
	}
	return out, nil
}

func (s *UserService) validateSupportAttachmentURL(ctx context.Context, rawURL string) error {
	parsed, err := neturl.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return errutil.NewInvalidArgumentError(ctx, "attachment media_url is invalid", map[string]string{"attachments": "media_url must be a valid absolute URL"})
	}

	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	cleanPath := strings.TrimPrefix(path.Clean(parsed.Path), "/")
	if cleanPath == "." {
		return errutil.NewInvalidArgumentError(ctx, "attachment media_url is invalid", map[string]string{"attachments": "media_url path is invalid"})
	}

	supportPrefix := "support/tickets/"
	switch {
	case host == normalizeConfiguredHost(s.config.Media.CDNDomain):
		if strings.HasPrefix(cleanPath, supportPrefix) {
			return nil
		}
	case host == normalizeConfiguredHost(s.config.Storage.Endpoint):
		bucket := strings.TrimSpace(s.config.Media.BucketName)
		if bucket != "" && strings.HasPrefix(cleanPath, bucket+"/") {
			objectPath := strings.TrimPrefix(cleanPath, bucket+"/")
			if strings.HasPrefix(objectPath, supportPrefix) {
				return nil
			}
		}
	case host == s.defaultMediaBucketHost():
		if strings.HasPrefix(cleanPath, supportPrefix) {
			return nil
		}
	}

	return errutil.NewInvalidArgumentError(ctx, "attachment media_url is invalid", map[string]string{"attachments": "media_url must point to a support attachment object"})
}

func isValidSupportMediaKind(kind string) bool {
	switch kind {
	case models.SupportAttachmentKindImage, models.SupportAttachmentKindVideo:
		return true
	default:
		return false
	}
}

func isAllowedSupportContentType(kind string, contentType string) bool {
	switch kind {
	case models.SupportAttachmentKindImage:
		return allowedSupportImageContentTypes[contentType]
	case models.SupportAttachmentKindVideo:
		return allowedSupportVideoContentTypes[contentType]
	default:
		return false
	}
}

func normalizeSupportMediaKind(kind string) string {
	return strings.ToLower(strings.TrimSpace(kind))
}

func sanitizeUploadFilename(filename string) string {
	filename = strings.TrimSpace(filename)
	filename = strings.ReplaceAll(filename, "/", "_")
	filename = strings.ReplaceAll(filename, "\\", "_")
	filename = strings.ReplaceAll(filename, "..", "_")
	return filename
}

func supportAttachmentExtension(filename string, contentType string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext != "" {
		return ext
	}
	exts, err := mime.ExtensionsByType(contentType)
	if err != nil || len(exts) == 0 {
		return ""
	}
	return strings.ToLower(exts[0])
}

func normalizeConfiguredHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := neturl.Parse(raw)
	if err != nil {
		raw = strings.TrimPrefix(raw, "https://")
		raw = strings.TrimPrefix(raw, "http://")
		return strings.ToLower(strings.TrimSpace(raw))
	}
	return strings.ToLower(strings.TrimSpace(parsed.Hostname()))
}

func (s *UserService) defaultMediaBucketHost() string {
	bucket := strings.TrimSpace(s.config.Media.BucketName)
	region := strings.TrimSpace(s.config.Storage.Region)
	if bucket == "" || region == "" {
		return ""
	}
	return strings.ToLower(fmt.Sprintf("%s.s3.%s.amazonaws.com", bucket, region))
}

func (s *UserService) buildMediaObjectURL(key string) string {
	if cdnURL := s.GetCDNURL(key, ""); cdnURL != "" {
		return cdnURL
	}

	bucket := strings.TrimSpace(s.config.Media.BucketName)
	if bucket == "" {
		return ""
	}
	key = strings.TrimPrefix(strings.TrimSpace(key), "/")
	endpoint := strings.TrimSpace(s.config.Storage.Endpoint)
	if endpoint != "" {
		if !strings.HasPrefix(endpoint, "http") {
			endpoint = "https://" + endpoint
		}
		return fmt.Sprintf("%s/%s/%s", strings.TrimRight(endpoint, "/"), bucket, key)
	}
	if host := s.defaultMediaBucketHost(); host != "" {
		return fmt.Sprintf("https://%s/%s", host, key)
	}
	return ""
}

func normalizeETag(etag string) string {
	return strings.Trim(strings.TrimSpace(etag), "\"")
}

func nullableTrimmedString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

// Avatar Upload

// allowedAvatarContentTypes defines allowed content types for avatar uploads
var allowedAvatarContentTypes = map[string]bool{
	"image/jpeg": true,
	"image/jpg":  true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
}

// maxAvatarFileSize is the maximum allowed file size for avatars (5MB)
const maxAvatarFileSize int64 = 5 * 1024 * 1024

func (s *UserService) InitiateAvatarUpload(ctx context.Context, userID uuid.UUID, filename string, fileSize int64, contentType string) (string, string, map[string]string, error) {
	// SECURITY: Validate content type
	if !allowedAvatarContentTypes[contentType] {
		return "", "", nil, errutil.NewInvalidArgumentError(ctx, "invalid content type, allowed: jpeg, png, gif, webp", map[string]string{"contentType": "must be an image type"})
	}

	// SECURITY: Validate file size
	if fileSize <= 0 || fileSize > maxAvatarFileSize {
		return "", "", nil, errutil.NewInvalidArgumentError(ctx, "invalid file size, max 5MB allowed", map[string]string{"fileSize": "must be between 1 byte and 5MB"})
	}

	// SECURITY: Sanitize filename (remove path separators)
	sanitizedFilename := strings.ReplaceAll(filename, "/", "_")
	sanitizedFilename = strings.ReplaceAll(sanitizedFilename, "\\", "_")
	sanitizedFilename = strings.ReplaceAll(sanitizedFilename, "..", "_")

	// Store in media bucket under /avatars (same CDN as video-service)
	key := fmt.Sprintf("avatars/%s/%d_%s", userID.String(), time.Now().Unix(), sanitizedFilename)
	mediaBucket := s.config.Media.BucketName

	req, err := s.presignClient.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(mediaBucket),
		Key:           aws.String(key),
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(fileSize),
	}, s3.WithPresignExpires(15*time.Minute))

	if err != nil {
		return "", "", nil, err
	}

	headers := make(map[string]string)
	for k, v := range req.SignedHeader {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}

	return req.URL, key, headers, nil
}

func (s *UserService) ConfirmAvatarUpload(ctx context.Context, userID uuid.UUID, uploadID, etag string) (*models.User, error) {
	// Simple validation, assuming uploadID is the Key
	key := uploadID

	// SECURITY: Validate that the upload belongs to this user
	// The key format is: avatars/{userID}/{timestamp}_{filename}
	expectedPrefix := fmt.Sprintf("avatars/%s/", userID.String())
	if !strings.HasPrefix(key, expectedPrefix) {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid upload", map[string]string{"uploadId": "upload does not belong to this user"})
	}

	mediaBucket := s.config.Media.BucketName

	// Check if object exists (optional but recommended)
	_, err := s.s3Client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(mediaBucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "failed to verify upload", map[string]string{"uploadId": "object not found or inaccessible"})
	}

	avatarURL := s.buildMediaObjectURL(key)
	if avatarURL == "" {
		return nil, errutil.NewInternalError(ctx, "failed to build avatar URL")
	}

	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	user.AvatarURL = &avatarURL
	if err := s.userRepo.Update(ctx, user); err != nil {
		return nil, err
	}

	return user, nil
}
