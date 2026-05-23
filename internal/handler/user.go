package handler

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/discoverysettings"
	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/presence"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
)

// UserHandler implements the UserService gRPC service.
// It coordinates between the incoming transport layer (ConnectRPC) and the internal business logic (service layer).
type UserHandler struct {
	service                  *service.UserService
	presenceService          *presence.Service
	discoverySettingsService feedDiscoverySettingsService
	gigClient                profileShareSummaryClient
	config                   *config.Config
}

// NewUserHandler creates a new instance of UserHandler with the provided service and configuration.
func NewUserHandler(
	service *service.UserService,
	presenceService *presence.Service,
	discoverySettingsService feedDiscoverySettingsService,
	gigClient profileShareSummaryClient,
	cfg *config.Config,
) *UserHandler {
	return &UserHandler{
		service:                  service,
		presenceService:          presenceService,
		discoverySettingsService: discoverySettingsService,
		gigClient:                gigClient,
		config:                   cfg,
	}
}

type feedDiscoverySettingsService interface {
	GetFeedDiscoverySettings(context.Context, uuid.UUID) (discoverysettings.Settings, error)
	UpdateFeedDiscoverySettings(context.Context, uuid.UUID, bool, int32) (discoverysettings.Settings, error)
}

// setMediaTokenCookie generates a fresh media CDN JWT and attaches it as a
// Set-Cookie header on the given ConnectRPC response. Errors are silently
// ignored so callers are never blocked by token generation failures.
func (h *UserHandler) setMediaTokenCookie(resp interface{ Header() http.Header }) {
	token, err := h.service.GenerateMediaToken()
	if err != nil || token == "" {
		return
	}
	cookie := fmt.Sprintf("vihi_media_token=%s; Path=/; Max-Age=21600; Secure; SameSite=None", token)
	resp.Header().Set("Set-Cookie", cookie)
}

// User CRUD operations

const minimumUserAgeYears = 18

func dateOnlyUTC(t time.Time) time.Time {
	utc := t.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

func adultCutoffDate(now time.Time) time.Time {
	today := dateOnlyUTC(now)
	cutoffYear := today.Year() - minimumUserAgeYears
	cutoffDay := today.Day()
	lastDayInCutoffMonth := time.Date(cutoffYear, today.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if cutoffDay > lastDayInCutoffMonth {
		cutoffDay = lastDayInCutoffMonth
	}
	return time.Date(cutoffYear, today.Month(), cutoffDay, 0, 0, 0, 0, time.UTC)
}

func parseAndValidateDateOfBirth(ctx context.Context, value string, now time.Time) (*time.Time, error) {
	dob, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid date_of_birth format", map[string]string{"date_of_birth": "must be YYYY-MM-DD"})
	}
	dob = dateOnlyUTC(dob)
	if dob.After(dateOnlyUTC(now)) {
		return nil, errutil.NewInvalidArgumentError(ctx, "date_of_birth cannot be in the future", map[string]string{"date_of_birth": "must not be in the future"})
	}
	if dob.After(adultCutoffDate(now)) {
		return nil, errutil.NewInvalidArgumentError(ctx, "user must be at least 18 years old", map[string]string{"date_of_birth": "must be at least 18 years ago"})
	}
	return &dob, nil
}

// Register handles the registration of a new user in the system.
// It takes user credentials and returns the created user profile.
func (h *UserHandler) Register(ctx context.Context, req *connect.Request[userv1.RegisterRequest]) (*connect.Response[userv1.RegisterResponse], error) {
	user, err := h.service.Register(ctx, req.Msg.Username, req.Msg.Email, req.Msg.Password, req.Msg.Phone)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.RegisterResponse{
		User: toProtoUserSelf(user),
	}), nil
}

func (h *UserHandler) ResendRegisterOTP(ctx context.Context, req *connect.Request[userv1.ResendRegisterOTPRequest]) (*connect.Response[userv1.ResendRegisterOTPResponse], error) {
	success, msg, retryAfter, err := h.service.ResendRegisterOTP(ctx, req.Msg.Email)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.ResendRegisterOTPResponse{
		Success:           success,
		Message:           msg,
		RetryAfterSeconds: retryAfter,
	}), nil
}

func (h *UserHandler) VerifyRegisterOTP(ctx context.Context, req *connect.Request[userv1.VerifyRegisterOTPRequest]) (*connect.Response[userv1.VerifyRegisterOTPResponse], error) {
	user, accessToken, refreshToken, expiresAt, err := h.service.VerifyRegisterOTP(ctx, req.Msg.Email, req.Msg.Code)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.VerifyRegisterOTPResponse{
		User:         toProtoUserSelf(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
	}), nil
}

// GetUser retrieves a single user profile by their unique identifier.
func (h *UserHandler) GetUser(ctx context.Context, req *connect.Request[userv1.GetUserRequest]) (*connect.Response[userv1.GetUserResponse], error) {
	id, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"id": "must be a valid UUID"})
	}

	// Get requester ID from context (may be nil for public requests)
	var requesterID *uuid.UUID
	if userIDStr := middleware.GetUserIDFromContext(ctx); userIDStr != "" {
		if parsed, err := uuid.Parse(userIDStr); err == nil {
			requesterID = &parsed
		}
	}

	user, err := h.service.GetUserWithBlockCheck(ctx, id, requesterID)
	if err != nil {
		return nil, err
	}

	isFollowing := false
	if requesterID != nil && *requesterID != id {
		isFollowing, _ = h.service.IsFollowing(ctx, *requesterID, id)
	}

	return connect.NewResponse(&userv1.GetUserResponse{
		User: toPublicUserWithFollowing(user, isFollowing),
	}), nil
}

// UpdateUser modifies an existing user profile.
// It supports partial updates using optional fields in the request.
func (h *UserHandler) UpdateUser(ctx context.Context, req *connect.Request[userv1.UpdateUserRequest]) (*connect.Response[userv1.UpdateUserResponse], error) {
	id, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"id": "must be a valid UUID"})
	}

	user, err := h.service.GetUser(ctx, id)
	if err != nil {
		return nil, err
	}

	if req.Msg.Username != nil {
		user.Username = *req.Msg.Username
	}
	// Note: Email and phone updates are handled via InitiateEmailChange/ConfirmEmailChange
	// and InitiatePhoneChange/ConfirmPhoneChange endpoints with OTP verification
	if req.Msg.AvatarUrl != nil {
		avatarVal := *req.Msg.AvatarUrl
		user.AvatarURL = &avatarVal
	}
	if req.Msg.Bio != nil {
		bioVal := *req.Msg.Bio
		user.Bio = &bioVal
	}
	if req.Msg.FirstName != nil {
		firstNameVal := *req.Msg.FirstName
		user.FirstName = &firstNameVal
	}
	if req.Msg.LastName != nil {
		lastNameVal := *req.Msg.LastName
		user.LastName = &lastNameVal
	}
	if req.Msg.Gender != nil {
		genderVal := genderEnumToString(*req.Msg.Gender)
		user.Gender = &genderVal
	}
	if req.Msg.DateOfBirth != nil {
		dob, err := parseAndValidateDateOfBirth(ctx, *req.Msg.DateOfBirth, time.Now())
		if err != nil {
			return nil, err
		}
		user.DateOfBirth = dob
	}
	if req.Msg.Country != nil {
		countryVal := *req.Msg.Country
		user.Country = &countryVal
	}

	updatedUser, err := h.service.UpdateUser(ctx, user)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UpdateUserResponse{
		User: toProtoUserSelf(updatedUser),
	}), nil
}

// genderEnumToString converts Gender proto enum to string
func genderEnumToString(g userv1.Gender) string {
	switch g {
	case userv1.Gender_GENDER_MALE:
		return "male"
	case userv1.Gender_GENDER_FEMALE:
		return "female"
	case userv1.Gender_GENDER_OTHER:
		return "other"
	case userv1.Gender_GENDER_PREFER_NOT_TO_SAY:
		return "prefer_not_to_say"
	default:
		return ""
	}
}

// DeleteUser permanently removes a user from the system.
func (h *UserHandler) DeleteUser(ctx context.Context, req *connect.Request[userv1.DeleteUserRequest]) (*connect.Response[userv1.DeleteUserResponse], error) {
	id, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"id": "must be a valid UUID"})
	}

	// Get requester info from context
	requesterID := middleware.GetUserIDFromContext(ctx)
	requesterRole := middleware.GetRoleFromContext(ctx)

	// Get target user to check their role
	targetUser, err := h.service.GetUser(ctx, id)
	if err != nil {
		return nil, err
	}

	// Check if requester can delete this user
	if !middleware.CanDeleteUser(requesterRole, requesterID, id.String(), targetUser.Role) {
		return nil, errutil.NewPermissionDeniedError(ctx, "cannot delete this user", nil)
	}

	if err := h.service.DeleteUser(ctx, id); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.DeleteUserResponse{
		Success: true,
	}), nil
}

// ListUsers retrieves a paginated list of all users in the system.
func (h *UserHandler) ListUsers(ctx context.Context, req *connect.Request[userv1.ListUsersRequest]) (*connect.Response[userv1.ListUsersResponse], error) {
	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}

	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}

	limit := int(pageSize)
	offset := int((page - 1) * pageSize)

	users, total, err := h.service.ListUsers(ctx, limit, offset)
	if err != nil {
		return nil, err
	}

	protoUsers := h.enrichPublicUsersWithFollowing(ctx, users)

	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))

	return connect.NewResponse(&userv1.ListUsersResponse{
		Users: protoUsers,
		Pagination: &commonv1.PaginationResponse{
			Page:        page,
			PageSize:    pageSize,
			TotalPages:  totalPages,
			TotalItems:  total,
			HasNext:     page < totalPages,
			HasPrevious: page > 1,
		},
	}), nil
}

// Authentication

// Authenticate verifies user credentials and returns a set of tokens (access and refresh).
func (h *UserHandler) Authenticate(ctx context.Context, req *connect.Request[userv1.AuthenticateRequest]) (*connect.Response[userv1.AuthenticateResponse], error) {
	user, accessToken, refreshToken, expiresAt, err := h.service.Authenticate(ctx, req.Msg.Email, req.Msg.Password)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.AuthenticateResponse{
		User:         toProtoUserSelf(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

// RefreshToken issues a new access token using a valid refresh token.
func (h *UserHandler) RefreshToken(ctx context.Context, req *connect.Request[userv1.RefreshTokenRequest]) (*connect.Response[userv1.RefreshTokenResponse], error) {
	accessToken, refreshToken, expiresAt, err := h.service.RefreshToken(ctx, req.Msg.RefreshToken)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.RefreshTokenResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

// Logout invalidates a user's session by revoking their refresh token.
func (h *UserHandler) Logout(ctx context.Context, req *connect.Request[userv1.LogoutRequest]) (*connect.Response[userv1.LogoutResponse], error) {
	if err := h.service.Logout(ctx, req.Msg.RefreshToken); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.LogoutResponse{
		Success: true,
	}), nil
}

// OTP operations

// SendOTP generates and sends a One-Time Password to the user's registered channel.
func (h *UserHandler) SendOTP(ctx context.Context, req *connect.Request[userv1.SendOTPRequest]) (*connect.Response[userv1.SendOTPResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	_, err = h.service.SendOTP(ctx, userID, req.Msg.Type.String(), req.Msg.Channel.String())
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.SendOTPResponse{
		Success: true,
		Message: "OTP sent successfully",
	}), nil
}

// VerifyOTP checks if the provided One-Time Password is correct for the user.
func (h *UserHandler) VerifyOTP(ctx context.Context, req *connect.Request[userv1.VerifyOTPRequest]) (*connect.Response[userv1.VerifyOTPResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	verified, err := h.service.VerifyOTP(ctx, userID, req.Msg.Code, req.Msg.Type.String())
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.VerifyOTPResponse{
		Verified: verified,
		Message:  "OTP verified successfully",
	}), nil
}

// Follow operations

func authUserIDFromContext(ctx context.Context) (uuid.UUID, error) {
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return uuid.Nil, errutil.NewConnectError(ctx, errutil.ErrUnauthenticated)
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return uuid.Nil, errutil.NewConnectError(ctx, errutil.ErrUnauthenticated)
	}
	return userID, nil
}

// FollowUser establishes a follow relationship between two users.
func (h *UserHandler) FollowUser(ctx context.Context, req *connect.Request[userv1.FollowUserRequest]) (*connect.Response[userv1.FollowUserResponse], error) {
	followerID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.TargetUserId == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "target_user_id is required", map[string]string{"targetUserId": "required"})
	}
	followingID, err := uuid.Parse(req.Msg.TargetUserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid target user id format", map[string]string{"targetUserId": "must be a valid UUID"})
	}

	if err := h.service.FollowUser(ctx, followerID, followingID); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.FollowUserResponse{
		Success: true,
	}), nil
}

// UnfollowUser removes a follow relationship between two users.
func (h *UserHandler) UnfollowUser(ctx context.Context, req *connect.Request[userv1.UnfollowUserRequest]) (*connect.Response[userv1.UnfollowUserResponse], error) {
	followerID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.TargetUserId == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "target_user_id is required", map[string]string{"targetUserId": "required"})
	}
	followingID, err := uuid.Parse(req.Msg.TargetUserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid target user id format", map[string]string{"targetUserId": "must be a valid UUID"})
	}

	if err := h.service.UnfollowUser(ctx, followerID, followingID); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UnfollowUserResponse{
		Success: true,
	}), nil
}

// GetFollowers retrieves a paginated list of users who are following the specified user.
func (h *UserHandler) GetFollowers(ctx context.Context, req *connect.Request[userv1.GetFollowersRequest]) (*connect.Response[userv1.GetFollowersResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}

	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}

	limit := int(pageSize)
	offset := int((page - 1) * pageSize)

	users, total, err := h.service.GetFollowers(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}

	protoUsers := h.enrichPublicUsersWithFollowing(ctx, users)

	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))

	return connect.NewResponse(&userv1.GetFollowersResponse{
		Followers: protoUsers,
		Pagination: &commonv1.PaginationResponse{
			Page:        page,
			PageSize:    pageSize,
			TotalPages:  totalPages,
			TotalItems:  total,
			HasNext:     page < totalPages,
			HasPrevious: page > 1,
		},
	}), nil
}

// GetFollowing retrieves a paginated list of users whom the specified user is following.
func (h *UserHandler) GetFollowing(ctx context.Context, req *connect.Request[userv1.GetFollowingRequest]) (*connect.Response[userv1.GetFollowingResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}

	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}

	limit := int(pageSize)
	offset := int((page - 1) * pageSize)

	users, total, err := h.service.GetFollowing(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}

	protoUsers := h.enrichPublicUsersWithFollowing(ctx, users)

	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))

	return connect.NewResponse(&userv1.GetFollowingResponse{
		Following: protoUsers,
		Pagination: &commonv1.PaginationResponse{
			Page:        page,
			PageSize:    pageSize,
			TotalPages:  totalPages,
			TotalItems:  total,
			HasNext:     page < totalPages,
			HasPrevious: page > 1,
		},
	}), nil
}

// Helpers

// Phone OTP Authentication

// SendPhoneLoginOTP sends an OTP to the phone number
func (h *UserHandler) SendPhoneLoginOTP(ctx context.Context, req *connect.Request[userv1.SendPhoneLoginOTPRequest]) (*connect.Response[userv1.SendPhoneLoginOTPResponse], error) {
	sent, retryAfter, err := h.service.SendPhoneLoginOTP(ctx, req.Msg.Phone, req.Msg.AndroidSmsRetrieverAppHash)
	if err != nil {
		return nil, err
	}

	// sent=true: OTP was sent, retryAfter is cooldown before next request
	// sent=false: OTP was NOT sent (rate limited/cooldown), retryAfter is wait time
	return connect.NewResponse(&userv1.SendPhoneLoginOTPResponse{
		Success:           sent,
		RetryAfterSeconds: retryAfter,
	}), nil
}

// VerifyPhoneLoginOTP verifies the OTP and logs in or creates a new user
func (h *UserHandler) VerifyPhoneLoginOTP(ctx context.Context, req *connect.Request[userv1.VerifyPhoneLoginOTPRequest]) (*connect.Response[userv1.VerifyPhoneLoginOTPResponse], error) {
	user, accessToken, refreshToken, expiresAt, isNewUser, err := h.service.VerifyPhoneLoginOTP(
		ctx, req.Msg.Phone, req.Msg.Code, req.Msg.DeviceId, req.Msg.DeviceName,
	)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.VerifyPhoneLoginOTPResponse{
		User:         toProtoUserSelf(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
		IsNewUser:    isNewUser,
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

// Google OAuth

// GoogleAuth authenticates a user with Google ID token (mobile flow)
func (h *UserHandler) GoogleAuth(ctx context.Context, req *connect.Request[userv1.GoogleAuthRequest]) (*connect.Response[userv1.GoogleAuthResponse], error) {
	user, accessToken, refreshToken, expiresAt, isNewUser, err := h.service.GoogleAuth(
		ctx, req.Msg.IdToken, req.Msg.DeviceId, req.Msg.DeviceName,
	)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.GoogleAuthResponse{
		User:         toProtoUserSelf(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
		IsNewUser:    isNewUser,
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

// GetGoogleAuthURL generates a Google OAuth authorization URL
func (h *UserHandler) GetGoogleAuthURL(ctx context.Context, req *connect.Request[userv1.GetGoogleAuthURLRequest]) (*connect.Response[userv1.GetGoogleAuthURLResponse], error) {
	authURL := h.service.GetGoogleAuthURL(req.Msg.RedirectUri, req.Msg.State)
	return connect.NewResponse(&userv1.GetGoogleAuthURLResponse{
		AuthUrl: authURL,
	}), nil
}

// GoogleAuthCallback handles Google OAuth callback (web flow)
func (h *UserHandler) GoogleAuthCallback(ctx context.Context, req *connect.Request[userv1.GoogleAuthCallbackRequest]) (*connect.Response[userv1.GoogleAuthCallbackResponse], error) {
	if req.Msg.Code == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "authorization code is required", map[string]string{"code": "cannot be empty"})
	}
	if req.Msg.GetRedirectUri() == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "redirect URI is required", map[string]string{"redirectUri": "cannot be empty"})
	}

	user, accessToken, refreshToken, expiresAt, isNewUser, err := h.service.GoogleAuthCallback(
		ctx,
		req.Msg.Code,
		req.Msg.GetRedirectUri(),
		req.Msg.DeviceId,
		req.Msg.DeviceName,
	)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.GoogleAuthCallbackResponse{
		User:         toProtoUserSelf(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
		IsNewUser:    isNewUser,
	}), nil
}

// Account Linking

// LinkGoogleAccount links a Google account to an existing user
func (h *UserHandler) LinkGoogleAccount(ctx context.Context, req *connect.Request[userv1.LinkGoogleAccountRequest]) (*connect.Response[userv1.LinkGoogleAccountResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	user, err := h.service.LinkGoogleAccount(ctx, userID, req.Msg.IdToken)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.LinkGoogleAccountResponse{
		Success: true,
		User:    toProtoUserSelf(user),
	}), nil
}

// Username Management

// UpdateUsername updates the username if allowed
func (h *UserHandler) UpdateUsername(ctx context.Context, req *connect.Request[userv1.UpdateUsernameRequest]) (*connect.Response[userv1.UpdateUsernameResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	user, nextChangeAt, err := h.service.UpdateUsername(ctx, userID, req.Msg.NewUsername)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UpdateUsernameResponse{
		User:                toProtoUserSelf(user),
		NextChangeAllowedAt: nextChangeAt.Unix(),
	}), nil
}

// Set Email (add or change email with OTP verification)

// InitiateSetEmail starts the process of setting email by sending an OTP to the new email
func (h *UserHandler) InitiateSetEmail(ctx context.Context, req *connect.Request[userv1.InitiateSetEmailRequest]) (*connect.Response[userv1.InitiateSetEmailResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	if req.Msg.Email == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "email is required", map[string]string{"email": "cannot be empty"})
	}

	sent, retryAfter, isChange, err := h.service.InitiateSetEmail(ctx, userID, req.Msg.Email)
	if err != nil {
		return nil, err
	}

	message := "OTP sent to the email address"
	if !sent {
		message = "Please wait before requesting another OTP"
	}

	return connect.NewResponse(&userv1.InitiateSetEmailResponse{
		Success:           sent,
		Message:           message,
		RetryAfterSeconds: retryAfter,
		IsChange:          isChange,
	}), nil
}

// ConfirmSetEmail verifies the OTP and sets the email address
func (h *UserHandler) ConfirmSetEmail(ctx context.Context, req *connect.Request[userv1.ConfirmSetEmailRequest]) (*connect.Response[userv1.ConfirmSetEmailResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	if req.Msg.Email == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "email is required", map[string]string{"email": "cannot be empty"})
	}

	if req.Msg.Code == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "OTP code is required", map[string]string{"code": "cannot be empty"})
	}

	user, err := h.service.ConfirmSetEmail(ctx, userID, req.Msg.Email, req.Msg.Code)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.ConfirmSetEmailResponse{
		Success: true,
		User:    toProtoUserSelf(user),
	}), nil
}

// Set Phone (add or change phone with OTP verification)

// InitiateSetPhone starts the process of setting phone by sending an OTP to the new phone
func (h *UserHandler) InitiateSetPhone(ctx context.Context, req *connect.Request[userv1.InitiateSetPhoneRequest]) (*connect.Response[userv1.InitiateSetPhoneResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	if req.Msg.Phone == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "phone is required", map[string]string{"phone": "cannot be empty"})
	}

	sent, retryAfter, isChange, err := h.service.InitiateSetPhone(ctx, userID, req.Msg.Phone)
	if err != nil {
		return nil, err
	}

	message := "OTP sent to the phone number"
	if !sent {
		message = "Please wait before requesting another OTP"
	}

	return connect.NewResponse(&userv1.InitiateSetPhoneResponse{
		Success:           sent,
		Message:           message,
		RetryAfterSeconds: retryAfter,
		IsChange:          isChange,
	}), nil
}

// ConfirmSetPhone verifies the OTP and sets the phone number
func (h *UserHandler) ConfirmSetPhone(ctx context.Context, req *connect.Request[userv1.ConfirmSetPhoneRequest]) (*connect.Response[userv1.ConfirmSetPhoneResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	if req.Msg.Phone == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "phone is required", map[string]string{"phone": "cannot be empty"})
	}

	if req.Msg.Code == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "OTP code is required", map[string]string{"code": "cannot be empty"})
	}

	user, err := h.service.ConfirmSetPhone(ctx, userID, req.Msg.Phone, req.Msg.Code)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.ConfirmSetPhoneResponse{
		Success: true,
		User:    toProtoUserSelf(user),
	}), nil
}

// Password Change (with OTP verification)

// InitiatePasswordChange starts the password change process by sending an OTP
func (h *UserHandler) InitiatePasswordChange(ctx context.Context, req *connect.Request[userv1.InitiatePasswordChangeRequest]) (*connect.Response[userv1.InitiatePasswordChangeResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	// Determine channel from proto enum
	channel := "email"
	if req.Msg.Channel == userv1.OTPChannel_OTP_CHANNEL_SMS {
		channel = "sms"
	}

	sent, retryAfter, maskedRecipient, err := h.service.InitiatePasswordChange(ctx, userID, channel)
	if err != nil {
		return nil, err
	}

	message := "OTP sent successfully"
	if !sent {
		message = "Please wait before requesting another OTP"
	}

	return connect.NewResponse(&userv1.InitiatePasswordChangeResponse{
		Success:           sent,
		Message:           message,
		RetryAfterSeconds: retryAfter,
		MaskedRecipient:   maskedRecipient,
	}), nil
}

// ConfirmPasswordChange verifies the OTP and updates the password
func (h *UserHandler) ConfirmPasswordChange(ctx context.Context, req *connect.Request[userv1.ConfirmPasswordChangeRequest]) (*connect.Response[userv1.ConfirmPasswordChangeResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	if req.Msg.Code == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "OTP code is required", map[string]string{"code": "cannot be empty"})
	}

	if req.Msg.NewPassword == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "new password is required", map[string]string{"newPassword": "cannot be empty"})
	}

	// Password strength validation is handled by the service layer
	user, err := h.service.ConfirmPasswordChange(ctx, userID, req.Msg.Code, req.Msg.NewPassword)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.ConfirmPasswordChangeResponse{
		Success: true,
		User:    toProtoUserSelf(user),
	}), nil
}

// Session Management

// GetActiveSessions returns all active sessions for a user
func (h *UserHandler) GetActiveSessions(ctx context.Context, req *connect.Request[userv1.GetActiveSessionsRequest]) (*connect.Response[userv1.GetActiveSessionsResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	sessions, err := h.service.GetActiveSessions(ctx, userID)
	if err != nil {
		return nil, err
	}

	protoSessions := make([]*userv1.Session, len(sessions))
	for i, sess := range sessions {
		protoSessions[i] = &userv1.Session{
			Id:         sess.ID.String(),
			DeviceId:   getStringValue(sess.DeviceID),
			DeviceName: getStringValue(sess.DeviceName),
			IpAddress:  getStringValue(sess.IPAddress),
			UserAgent:  getStringValue(sess.UserAgent),
			CreatedAt:  sess.CreatedAt.Unix(),
			ExpiresAt:  sess.ExpiresAt.Unix(),
		}
	}

	return connect.NewResponse(&userv1.GetActiveSessionsResponse{
		Sessions: protoSessions,
	}), nil
}

// RevokeSession revokes a specific session
func (h *UserHandler) RevokeSession(ctx context.Context, req *connect.Request[userv1.RevokeSessionRequest]) (*connect.Response[userv1.RevokeSessionResponse], error) {
	userID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}

	sessionID, err := uuid.Parse(req.Msg.SessionId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid session id format", map[string]string{"sessionId": "must be a valid UUID"})
	}

	if err := h.service.RevokeSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.RevokeSessionResponse{
		Success: true,
	}), nil
}

// Helpers

// toProtoUserSelf converts an internal User model to its public protobuf representation for self/user-facing APIs.
// Email/phone are only exposed after verification; the internal verified flag itself is never exposed publicly.
func toProtoUserSelf(u *models.User) *userv1.User {
	if u == nil {
		return nil
	}

	// Only expose email/phone after user is verified (security: don't leak unverified contact info)
	var email, phone string
	if u.Verified {
		email = getStringValue(u.Email)
		phone = getStringValue(u.Phone)
	}

	return buildProtoUser(u, email, phone)
}

// toProtoInternalUser converts an internal User model to its internal/admin protobuf representation.
// Always shows email/phone regardless of verification status (admins need full visibility).
// ONLY use this function in admin or internal-only APIs.
func toProtoInternalUser(u *models.User) *userv1.InternalUser {
	if u == nil {
		return nil
	}

	// Admins can see all email/phone regardless of verification status
	email := getStringValue(u.Email)
	phone := getStringValue(u.Phone)

	return buildProtoInternalUser(u, email, phone)
}

// buildProtoUser is the shared builder for User proto conversion.
func buildProtoUser(u *models.User, email, phone string) *userv1.User {
	// Determine auth provider
	var authProvider userv1.AuthProvider
	switch u.AuthProvider {
	case "local":
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_LOCAL
	case "phone":
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_PHONE
	case "google":
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_GOOGLE
	default:
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_UNSPECIFIED
	}

	// Determine gender
	var gender userv1.Gender
	if u.Gender != nil {
		switch *u.Gender {
		case "male":
			gender = userv1.Gender_GENDER_MALE
		case "female":
			gender = userv1.Gender_GENDER_FEMALE
		case "other":
			gender = userv1.Gender_GENDER_OTHER
		case "prefer_not_to_say":
			gender = userv1.Gender_GENDER_PREFER_NOT_TO_SAY
		default:
			gender = userv1.Gender_GENDER_UNSPECIFIED
		}
	}

	// Format date of birth
	var dateOfBirth string
	if u.DateOfBirth != nil {
		dateOfBirth = u.DateOfBirth.Format("2006-01-02")
	}

	// Calculate can_change_username and next_username_change_at
	canChange := canChangeUsername(u)
	var nextChangeAt int64
	if u.LastUsernameChange != nil {
		nextChangeAt = u.LastUsernameChange.Add(30 * 24 * time.Hour).Unix()
	}

	// Determine user role
	var role userv1.UserRole
	switch u.Role {
	case models.RoleUser:
		role = userv1.UserRole_USER_ROLE_USER
	case models.RoleAdmin:
		role = userv1.UserRole_USER_ROLE_ADMIN
	case models.RoleSuperAdmin:
		role = userv1.UserRole_USER_ROLE_SUPER_ADMIN
	default:
		role = userv1.UserRole_USER_ROLE_USER
	}

	// Ban status
	var bannedUntil int64
	if u.BannedUntil != nil {
		bannedUntil = u.BannedUntil.Unix()
	}

	// Deletion status
	var deletionScheduledAt int64
	if u.DeletionScheduledAt != nil {
		deletionScheduledAt = u.DeletionScheduledAt.Unix()
	}

	p := &userv1.User{
		Id:                   u.ID.String(),
		Username:             u.Username,
		Email:                email,
		Phone:                phone,
		AvatarUrl:            getStringValue(u.AvatarURL),
		Bio:                  getStringValue(u.Bio),
		FirstName:            getStringValue(u.FirstName),
		LastName:             getStringValue(u.LastName),
		Gender:               gender,
		DateOfBirth:          dateOfBirth,
		Country:              getStringValue(u.Country),
		AuthProvider:         authProvider,
		CanChangeUsername:    canChange,
		NextUsernameChangeAt: nextChangeAt,
		HasPassword:          u.PasswordHash != nil && *u.PasswordHash != "",
		Role:                 role,
		IsBanned:             u.IsBannedNow(),
		BannedUntil:          bannedUntil,
		BanReason:            getStringValue(u.BanReason),
		HasGoogleLinked:      u.HasGoogleLinked(),
		DeletionPending:      u.DeletionPending,
		DeletionScheduledAt:  deletionScheduledAt,
		FollowerCount:        u.FollowerCount,
		FollowingCount:       u.FollowingCount,
		CreatedAt:            u.CreatedAt.Unix(),
		UpdatedAt:            u.UpdatedAt.Unix(),
	}
	return p
}

func buildProtoInternalUser(
	u *models.User,
	email, phone string,
) *userv1.InternalUser {
	// Determine auth provider
	var authProvider userv1.AuthProvider
	switch u.AuthProvider {
	case "local":
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_LOCAL
	case "phone":
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_PHONE
	case "google":
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_GOOGLE
	default:
		authProvider = userv1.AuthProvider_AUTH_PROVIDER_UNSPECIFIED
	}

	// Determine gender
	var gender userv1.Gender
	if u.Gender != nil {
		switch *u.Gender {
		case "male":
			gender = userv1.Gender_GENDER_MALE
		case "female":
			gender = userv1.Gender_GENDER_FEMALE
		case "other":
			gender = userv1.Gender_GENDER_OTHER
		case "prefer_not_to_say":
			gender = userv1.Gender_GENDER_PREFER_NOT_TO_SAY
		default:
			gender = userv1.Gender_GENDER_UNSPECIFIED
		}
	}

	var dateOfBirth string
	if u.DateOfBirth != nil {
		dateOfBirth = u.DateOfBirth.Format("2006-01-02")
	}

	canChange := canChangeUsername(u)
	var nextChangeAt int64
	if u.LastUsernameChange != nil {
		nextChangeAt = u.LastUsernameChange.Add(30 * 24 * time.Hour).Unix()
	}

	var role userv1.UserRole
	switch u.Role {
	case models.RoleUser:
		role = userv1.UserRole_USER_ROLE_USER
	case models.RoleAdmin:
		role = userv1.UserRole_USER_ROLE_ADMIN
	case models.RoleSuperAdmin:
		role = userv1.UserRole_USER_ROLE_SUPER_ADMIN
	default:
		role = userv1.UserRole_USER_ROLE_USER
	}

	var bannedUntil int64
	if u.BannedUntil != nil {
		bannedUntil = u.BannedUntil.Unix()
	}

	var deletionScheduledAt int64
	if u.DeletionScheduledAt != nil {
		deletionScheduledAt = u.DeletionScheduledAt.Unix()
	}

	return &userv1.InternalUser{
		Id:                   u.ID.String(),
		Username:             u.Username,
		Email:                email,
		Phone:                phone,
		AvatarUrl:            getStringValue(u.AvatarURL),
		Bio:                  getStringValue(u.Bio),
		FirstName:            getStringValue(u.FirstName),
		LastName:             getStringValue(u.LastName),
		Gender:               gender,
		DateOfBirth:          dateOfBirth,
		Country:              getStringValue(u.Country),
		AuthProvider:         authProvider,
		CanChangeUsername:    canChange,
		NextUsernameChangeAt: nextChangeAt,
		HasPassword:          u.PasswordHash != nil && *u.PasswordHash != "",
		Role:                 role,
		IsBanned:             u.IsBannedNow(),
		BannedUntil:          bannedUntil,
		BanReason:            getStringValue(u.BanReason),
		HasGoogleLinked:      u.HasGoogleLinked(),
		DeletionPending:      u.DeletionPending,
		DeletionScheduledAt:  deletionScheduledAt,
		FollowerCount:        u.FollowerCount,
		FollowingCount:       u.FollowingCount,
		CreatedAt:            u.CreatedAt.Unix(),
		UpdatedAt:            u.UpdatedAt.Unix(),
		Verified:             u.Verified,
	}
}

// toUserSummary converts an internal User model to UserSummary (minimal fields for feed/profile creator display).
func toUserSummary(u *models.User) *userv1.UserSummary {
	if u == nil {
		return nil
	}
	displayName := strings.TrimSpace(getStringValue(u.FirstName) + " " + getStringValue(u.LastName))
	if displayName == "" {
		displayName = u.Username
	}
	return &userv1.UserSummary{
		Id:          u.ID.String(),
		Username:    u.Username,
		DisplayName: displayName,
		AvatarUrl:   getStringValue(u.AvatarURL),
	}
}

// enrichPublicUsersWithFollowing converts users to PublicUser slice with is_following set from the authenticated viewer.
func (h *UserHandler) enrichPublicUsersWithFollowing(ctx context.Context, users []*models.User) []*userv1.PublicUser {
	if len(users) == 0 {
		return nil
	}
	requesterIDStr := middleware.GetUserIDFromContext(ctx)
	if requesterIDStr == "" {
		protoUsers := make([]*userv1.PublicUser, len(users))
		for i, u := range users {
			protoUsers[i] = toPublicUserWithFollowing(u, false)
		}
		return protoUsers
	}
	requesterID, err := uuid.Parse(requesterIDStr)
	if err != nil {
		protoUsers := make([]*userv1.PublicUser, len(users))
		for i, u := range users {
			protoUsers[i] = toPublicUserWithFollowing(u, false)
		}
		return protoUsers
	}
	ids := make([]uuid.UUID, 0, len(users))
	for _, u := range users {
		if u.ID != requesterID {
			ids = append(ids, u.ID)
		}
	}
	followingMap, _ := h.service.IsFollowingBatch(ctx, requesterID, ids)
	protoUsers := make([]*userv1.PublicUser, len(users))
	for i, u := range users {
		isFollowing := followingMap[u.ID]
		protoUsers[i] = toPublicUserWithFollowing(u, isFollowing)
	}
	return protoUsers
}

// toPublicUser converts an internal User model to its Public Protobuf representation (safe for public exposure).
// Use toPublicUserWithFollowing when the viewer's follow state is known.
func toPublicUser(u *models.User) *userv1.PublicUser {
	return toPublicUserWithFollowing(u, false)
}

// toPublicUserWithFollowing converts an internal User model to PublicUser with is_following set.
func toPublicUserWithFollowing(u *models.User, isFollowing bool) *userv1.PublicUser {
	if u == nil {
		return nil
	}
	return &userv1.PublicUser{
		Id:             u.ID.String(),
		Username:       u.Username,
		AvatarUrl:      getStringValue(u.AvatarURL),
		Bio:            getStringValue(u.Bio),
		CreatedAt:      u.CreatedAt.Unix(),
		FirstName:      getStringValue(u.FirstName),
		LastName:       getStringValue(u.LastName),
		FollowerCount:  u.FollowerCount,
		FollowingCount: u.FollowingCount,
		IsFollowing:    isFollowing,
	}
}

func notificationActorDisplayName(u *models.User) string {
	if u == nil {
		return ""
	}
	first := strings.TrimSpace(getStringValue(u.FirstName))
	last := strings.TrimSpace(getStringValue(u.LastName))
	full := strings.TrimSpace(strings.Join([]string{first, last}, " "))
	if full != "" {
		return full
	}
	return strings.TrimSpace(u.Username)
}

// getStringValue safely gets string value from pointer
func getStringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// canChangeUsername checks if user can change username (same logic as service)
func canChangeUsername(user *models.User) bool {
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

// ============================================================================
// NEW API HANDLERS
// ============================================================================

// Forgot Password Flow

func (h *UserHandler) InitiateForgotPassword(ctx context.Context, req *connect.Request[userv1.InitiateForgotPasswordRequest]) (*connect.Response[userv1.InitiateForgotPasswordResponse], error) {
	if req.Msg.Identifier == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "identifier is required", map[string]string{"identifier": "required"})
	}

	maskedRecipient, retryAfter, err := h.service.InitiateForgotPassword(ctx, req.Msg.Identifier)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.InitiateForgotPasswordResponse{
		Success:           true,
		Message:           "If an account exists with this identifier, an OTP has been sent",
		RetryAfterSeconds: retryAfter,
		MaskedRecipient:   maskedRecipient,
	}), nil
}

func (h *UserHandler) ConfirmForgotPassword(ctx context.Context, req *connect.Request[userv1.ConfirmForgotPasswordRequest]) (*connect.Response[userv1.ConfirmForgotPasswordResponse], error) {
	if req.Msg.Identifier == "" || req.Msg.Code == "" || req.Msg.NewPassword == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "identifier, code, and new_password are required", nil)
	}

	if err := h.service.ConfirmForgotPassword(ctx, req.Msg.Identifier, req.Msg.Code, req.Msg.NewPassword); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.ConfirmForgotPasswordResponse{
		Success: true,
		Message: "Password has been reset successfully",
	}), nil
}

// GetMe - Get current authenticated user

func (h *UserHandler) GetMe(ctx context.Context, req *connect.Request[userv1.GetMeRequest]) (*connect.Response[userv1.GetMeResponse], error) {
	userID := middleware.GetUserIDFromContext(ctx)
	if userID == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "user not authenticated", nil)
	}

	id, err := uuid.Parse(userID)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	user, err := h.service.GetMe(ctx, id)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.GetMeResponse{
		User: toProtoUserSelf(user),
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

// GetUserByUsername

func (h *UserHandler) GetUserByUsername(ctx context.Context, req *connect.Request[userv1.GetUserByUsernameRequest]) (*connect.Response[userv1.GetUserByUsernameResponse], error) {
	if req.Msg.Username == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "username is required", nil)
	}

	// Get requester ID from context (may be nil for public requests)
	var requesterID *uuid.UUID
	if userIDStr := middleware.GetUserIDFromContext(ctx); userIDStr != "" {
		if parsed, err := uuid.Parse(userIDStr); err == nil {
			requesterID = &parsed
		}
	}

	user, err := h.service.GetUserByUsernameWithBlockCheck(ctx, req.Msg.Username, requesterID)
	if err != nil {
		return nil, err
	}

	isFollowing := false
	if requesterID != nil && *requesterID != user.ID {
		isFollowing, _ = h.service.IsFollowing(ctx, *requesterID, user.ID)
	}

	return connect.NewResponse(&userv1.GetUserByUsernameResponse{
		User: toPublicUserWithFollowing(user, isFollowing),
	}), nil
}

func (h *UserHandler) GetProfileSharePreview(
	ctx context.Context,
	req *connect.Request[userv1.GetProfileSharePreviewRequest],
) (*connect.Response[userv1.GetProfileSharePreviewResponse], error) {
	resp, err := buildProfileSharePreview(ctx, h.service, h.gigClient, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

// GetUserSummaries returns minimal user info by IDs (e.g. for feed creator display). Requires auth. Capped at 100 IDs per request.
func (h *UserHandler) GetUserSummaries(ctx context.Context, req *connect.Request[userv1.GetUserSummariesRequest]) (*connect.Response[userv1.GetUserSummariesResponse], error) {
	if len(req.Msg.UserIds) == 0 {
		return connect.NewResponse(&userv1.GetUserSummariesResponse{Users: nil}), nil
	}
	const maxIDs = 100
	ids := req.Msg.UserIds
	if len(ids) > maxIDs {
		ids = ids[:maxIDs]
	}

	var requesterID *uuid.UUID
	if userIDStr := middleware.GetUserIDFromContext(ctx); userIDStr != "" {
		if parsed, err := uuid.Parse(userIDStr); err == nil {
			requesterID = &parsed
		}
	}

	users := make([]*userv1.UserSummary, 0, len(ids))
	for _, idStr := range ids {
		if idStr == "" {
			continue
		}
		id, err := uuid.Parse(idStr)
		if err != nil {
			continue
		}
		user, err := h.service.GetUserWithBlockCheck(ctx, id, requesterID)
		if err != nil {
			continue
		}
		users = append(users, toUserSummary(user))
	}
	return connect.NewResponse(&userv1.GetUserSummariesResponse{Users: users}), nil
}

func (h *UserHandler) BatchGetNotificationActorViews(
	ctx context.Context,
	req *connect.Request[userv1.BatchGetNotificationActorViewsRequest],
) (*connect.Response[userv1.BatchGetNotificationActorViewsResponse], error) {
	viewerIDStr := middleware.GetUserIDFromContext(ctx)
	if viewerIDStr == "" {
		return nil, errutil.NewConnectError(ctx, errutil.ErrUnauthenticated)
	}
	viewerID, err := uuid.Parse(viewerIDStr)
	if err != nil || viewerID == uuid.Nil {
		return nil, errutil.NewConnectError(ctx, errutil.ErrUnauthenticated)
	}
	if len(req.Msg.UserIds) == 0 {
		return connect.NewResponse(&userv1.BatchGetNotificationActorViewsResponse{Views: nil}), nil
	}

	const maxIDs = 100
	rawIDs := req.Msg.UserIds
	if len(rawIDs) > maxIDs {
		rawIDs = rawIDs[:maxIDs]
	}

	parsedIDs := make([]uuid.UUID, 0, len(rawIDs))
	orderedIDs := make([]uuid.UUID, 0, len(rawIDs))
	seen := make(map[uuid.UUID]struct{}, len(rawIDs))
	for _, rawID := range rawIDs {
		id, parseErr := uuid.Parse(strings.TrimSpace(rawID))
		if parseErr != nil || id == uuid.Nil {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		orderedIDs = append(orderedIDs, id)
		if id != viewerID {
			parsedIDs = append(parsedIDs, id)
		}
	}

	followingMap, err := h.service.IsFollowingBatch(ctx, viewerID, parsedIDs)
	if err != nil {
		return nil, err
	}

	views := make([]*userv1.NotificationActorView, 0, len(orderedIDs))
	for _, targetID := range orderedIDs {
		user, userErr := h.service.GetUserWithBlockCheck(ctx, targetID, &viewerID)
		if userErr != nil || user == nil {
			continue
		}
		views = append(views, &userv1.NotificationActorView{
			UserId:      user.ID.String(),
			DisplayName: notificationActorDisplayName(user),
			AvatarUrl:   getStringValue(user.AvatarURL),
			IsFollowing: targetID == viewerID || followingMap[targetID],
		})
	}

	return connect.NewResponse(&userv1.BatchGetNotificationActorViewsResponse{
		Views: views,
	}), nil
}

// SearchUsers

func (h *UserHandler) SearchUsers(ctx context.Context, req *connect.Request[userv1.SearchUsersRequest]) (*connect.Response[userv1.SearchUsersResponse], error) {
	if req.Msg.Query == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "query is required", nil)
	}

	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}
	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}

	// Get requester ID from context (may be nil for public requests)
	var requesterID *uuid.UUID
	if userIDStr := middleware.GetUserIDFromContext(ctx); userIDStr != "" {
		if parsed, err := uuid.Parse(userIDStr); err == nil {
			requesterID = &parsed
		}
	}

	offset := (page - 1) * pageSize
	users, total, err := h.service.SearchUsersWithBlockFilter(ctx, req.Msg.Query, requesterID, int(pageSize), int(offset))
	if err != nil {
		return nil, err
	}

	protoUsers := make([]*userv1.PublicUser, len(users))
	for i, u := range users {
		protoUsers[i] = toPublicUser(u)
	}

	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))

	return connect.NewResponse(&userv1.SearchUsersResponse{
		Users: protoUsers,
		Pagination: &commonv1.PaginationResponse{
			Page:        page,
			PageSize:    pageSize,
			TotalItems:  total,
			TotalPages:  totalPages,
			HasNext:     page < totalPages,
			HasPrevious: page > 1,
		},
	}), nil
}

// Availability Checks

func (h *UserHandler) CheckUsernameAvailability(ctx context.Context, req *connect.Request[userv1.CheckUsernameAvailabilityRequest]) (*connect.Response[userv1.CheckUsernameAvailabilityResponse], error) {
	available, message, err := h.service.CheckUsernameAvailability(ctx, req.Msg.Username)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.CheckUsernameAvailabilityResponse{
		Available: available,
		Message:   message,
	}), nil
}

func (h *UserHandler) CheckEmailAvailability(ctx context.Context, req *connect.Request[userv1.CheckEmailAvailabilityRequest]) (*connect.Response[userv1.CheckEmailAvailabilityResponse], error) {
	available, message, err := h.service.CheckEmailAvailability(ctx, req.Msg.Email)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.CheckEmailAvailabilityResponse{
		Available: available,
		Message:   message,
	}), nil
}

func (h *UserHandler) CheckPhoneAvailability(ctx context.Context, req *connect.Request[userv1.CheckPhoneAvailabilityRequest]) (*connect.Response[userv1.CheckPhoneAvailabilityResponse], error) {
	available, message, err := h.service.CheckPhoneAvailability(ctx, req.Msg.Phone)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.CheckPhoneAvailabilityResponse{
		Available: available,
		Message:   message,
	}), nil
}

// RevokeAllSessions

func (h *UserHandler) RevokeAllSessions(ctx context.Context, req *connect.Request[userv1.RevokeAllSessionsRequest]) (*connect.Response[userv1.RevokeAllSessionsResponse], error) {
	id, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	// Get current session ID if excluding current
	var currentSessionID *uuid.UUID
	// Note: In a real implementation, you'd extract this from the current token/session

	count, err := h.service.RevokeAllSessions(ctx, id, req.Msg.ExcludeCurrent, currentSessionID)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.RevokeAllSessionsResponse{
		Success:         true,
		SessionsRevoked: int32(count),
	}), nil
}

// Block/Unblock Users

func (h *UserHandler) BlockUser(ctx context.Context, req *connect.Request[userv1.BlockUserRequest]) (*connect.Response[userv1.BlockUserResponse], error) {
	blockerID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	blockedID, err := uuid.Parse(req.Msg.BlockedId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid blocked id", nil)
	}

	if err := h.service.BlockUser(ctx, blockerID, blockedID); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.BlockUserResponse{
		Success: true,
	}), nil
}

func (h *UserHandler) UnblockUser(ctx context.Context, req *connect.Request[userv1.UnblockUserRequest]) (*connect.Response[userv1.UnblockUserResponse], error) {
	blockerID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	blockedID, err := uuid.Parse(req.Msg.BlockedId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid blocked id", nil)
	}

	if err := h.service.UnblockUser(ctx, blockerID, blockedID); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UnblockUserResponse{
		Success: true,
	}), nil
}

func blockStatusResponse(
	ctx context.Context,
	svc *service.UserService,
	requesterID uuid.UUID,
	targetID uuid.UUID,
) (*userv1.GetBlockStatusResponse, error) {
	requesterBlockedTarget, err := svc.IsBlocked(ctx, requesterID, targetID)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	targetBlockedRequester, err := svc.IsBlocked(ctx, targetID, requesterID)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	return &userv1.GetBlockStatusResponse{
		Blocked:                requesterBlockedTarget || targetBlockedRequester,
		RequesterBlockedTarget: requesterBlockedTarget,
		TargetBlockedRequester: targetBlockedRequester,
	}, nil
}

func (h *UserHandler) GetBlockStatus(ctx context.Context, req *connect.Request[userv1.GetBlockStatusRequest]) (*connect.Response[userv1.GetBlockStatusResponse], error) {
	requesterID, err := uuid.Parse(req.Msg.GetRequesterId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid requester id format", map[string]string{"requesterId": "must be a valid UUID"})
	}
	targetID, err := uuid.Parse(req.Msg.GetTargetUserId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid target user id format", map[string]string{"targetUserId": "must be a valid UUID"})
	}

	resp, err := blockStatusResponse(ctx, h.service, requesterID, targetID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

func (h *UserHandler) GetBlockedUsers(ctx context.Context, req *connect.Request[userv1.GetBlockedUsersRequest]) (*connect.Response[userv1.GetBlockedUsersResponse], error) {
	id, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}
	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}

	offset := (page - 1) * pageSize
	users, total, err := h.service.GetBlockedUsers(ctx, id, int(pageSize), int(offset))
	if err != nil {
		return nil, err
	}

	protoUsers := make([]*userv1.PublicUser, len(users))
	for i, u := range users {
		protoUsers[i] = toPublicUser(u)
	}

	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))

	return connect.NewResponse(&userv1.GetBlockedUsersResponse{
		BlockedUsers: protoUsers,
		Pagination: &commonv1.PaginationResponse{
			Page:        page,
			PageSize:    pageSize,
			TotalItems:  total,
			TotalPages:  totalPages,
			HasNext:     page < totalPages,
			HasPrevious: page > 1,
		},
	}), nil
}

// Admin Operations

func (h *UserHandler) UpdateUserRole(ctx context.Context, req *connect.Request[userv1.UpdateUserRoleRequest]) (*connect.Response[userv1.UpdateUserRoleResponse], error) {
	id, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	// Convert proto role to string
	var roleStr string
	switch req.Msg.NewRole {
	case userv1.UserRole_USER_ROLE_USER:
		roleStr = models.RoleUser
	case userv1.UserRole_USER_ROLE_ADMIN:
		roleStr = models.RoleAdmin
	default:
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid role", nil)
	}

	user, err := h.service.UpdateUserRole(ctx, id, roleStr)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UpdateUserRoleResponse{
		Success: true,
		User:    toProtoInternalUser(user),
	}), nil
}

func (h *UserHandler) BanUser(ctx context.Context, req *connect.Request[userv1.BanUserRequest]) (*connect.Response[userv1.BanUserResponse], error) {
	targetID, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	// Get admin ID from context
	adminIDStr := middleware.GetUserIDFromContext(ctx)
	adminID, err := uuid.Parse(adminIDStr)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid admin id", nil)
	}

	var banUntil *time.Time
	if req.Msg.BanUntil > 0 {
		t := time.Unix(req.Msg.BanUntil, 0)
		banUntil = &t
	}

	user, err := h.service.BanUser(ctx, targetID, adminID, req.Msg.Reason, banUntil)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.BanUserResponse{
		Success: true,
		User:    toProtoInternalUser(user),
	}), nil
}

func (h *UserHandler) UnbanUser(ctx context.Context, req *connect.Request[userv1.UnbanUserRequest]) (*connect.Response[userv1.UnbanUserResponse], error) {
	id, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	user, err := h.service.UnbanUser(ctx, id)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UnbanUserResponse{
		Success: true,
		User:    toProtoInternalUser(user),
	}), nil
}

func (h *UserHandler) GetUsersByRole(ctx context.Context, req *connect.Request[userv1.GetUsersByRoleRequest]) (*connect.Response[userv1.GetUsersByRoleResponse], error) {
	var roleStr string
	switch req.Msg.Role {
	case userv1.UserRole_USER_ROLE_USER:
		roleStr = models.RoleUser
	case userv1.UserRole_USER_ROLE_ADMIN:
		roleStr = models.RoleAdmin
	case userv1.UserRole_USER_ROLE_SUPER_ADMIN:
		roleStr = models.RoleSuperAdmin
	default:
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid role", nil)
	}

	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}
	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}

	offset := (page - 1) * pageSize
	users, total, err := h.service.GetUsersByRole(ctx, roleStr, int(pageSize), int(offset))
	if err != nil {
		return nil, err
	}

	protoUsers := make([]*userv1.InternalUser, len(users))
	for i, u := range users {
		protoUsers[i] = toProtoInternalUser(u)
	}

	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))

	return connect.NewResponse(&userv1.GetUsersByRoleResponse{
		Users: protoUsers,
		Pagination: &commonv1.PaginationResponse{
			Page:        page,
			PageSize:    pageSize,
			TotalItems:  total,
			TotalPages:  totalPages,
			HasNext:     page < totalPages,
			HasPrevious: page > 1,
		},
	}), nil
}

// Account Management

func (h *UserHandler) UnlinkGoogleAccount(ctx context.Context, req *connect.Request[userv1.UnlinkGoogleAccountRequest]) (*connect.Response[userv1.UnlinkGoogleAccountResponse], error) {
	id, err := uuid.Parse(req.Msg.UserId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id", nil)
	}

	user, err := h.service.UnlinkGoogleAccount(ctx, id)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UnlinkGoogleAccountResponse{
		Success: true,
		User:    toProtoUserSelf(user),
	}), nil
}

func (h *UserHandler) RequestAccountDeletion(ctx context.Context, req *connect.Request[userv1.RequestAccountDeletionRequest]) (*connect.Response[userv1.RequestAccountDeletionResponse], error) {
	id, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.UserId != "" && req.Msg.UserId != id.String() {
		return nil, errutil.NewPermissionDeniedError(ctx, "cannot request deletion for another user", nil)
	}

	_, err = h.service.RequestAccountDeletion(ctx, id)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.RequestAccountDeletionResponse{
		Success: true,
		Message: "Account deletion scheduled",
	}), nil
}

func (h *UserHandler) ConfirmAccountDeletion(ctx context.Context, req *connect.Request[userv1.ConfirmAccountDeletionRequest]) (*connect.Response[userv1.ConfirmAccountDeletionResponse], error) {
	id, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.UserId != "" && req.Msg.UserId != id.String() {
		return nil, errutil.NewPermissionDeniedError(ctx, "cannot request deletion for another user", nil)
	}

	deletionTime, err := h.service.ConfirmAccountDeletion(ctx, id, req.Msg.Code)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.ConfirmAccountDeletionResponse{
		Success:             true,
		Message:             "Account deletion scheduled",
		DeletionScheduledAt: deletionTime.Unix(),
	}), nil
}

func (h *UserHandler) CancelAccountDeletion(ctx context.Context, req *connect.Request[userv1.CancelAccountDeletionRequest]) (*connect.Response[userv1.CancelAccountDeletionResponse], error) {
	id, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.UserId != "" && req.Msg.UserId != id.String() {
		return nil, errutil.NewPermissionDeniedError(ctx, "cannot cancel deletion for another user", nil)
	}

	if err := h.service.CancelAccountDeletion(ctx, id); err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.CancelAccountDeletionResponse{
		Success: true,
		Message: "Account deletion cancelled",
	}), nil
}

// Avatar Upload

func (h *UserHandler) InitiateAvatarUpload(ctx context.Context, req *connect.Request[userv1.InitiateAvatarUploadRequest]) (*connect.Response[userv1.InitiateAvatarUploadResponse], error) {
	// Get User ID from context (AuthMiddleware ensures it's set for authenticated routes)
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return nil, errutil.ErrUnauthenticated
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errutil.ErrUnauthenticated
	}

	if req.Msg.Filename == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "filename is required", map[string]string{"filename": "cannot be empty"})
	}

	uploadURL, uploadID, headers, err := h.service.InitiateAvatarUpload(ctx, userID, req.Msg.Filename, req.Msg.FileSize, req.Msg.ContentType)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.InitiateAvatarUploadResponse{
		UploadUrl: uploadURL,
		UploadId:  uploadID,
		Headers:   headers,
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

func (h *UserHandler) ConfirmAvatarUpload(ctx context.Context, req *connect.Request[userv1.ConfirmAvatarUploadRequest]) (*connect.Response[userv1.ConfirmAvatarUploadResponse], error) {
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return nil, errutil.ErrUnauthenticated
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errutil.ErrUnauthenticated
	}

	if req.Msg.UploadId == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "upload_id is required", map[string]string{"upload_id": "cannot be empty"})
	}

	user, err := h.service.ConfirmAvatarUpload(ctx, userID, req.Msg.UploadId, req.Msg.Etag)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.ConfirmAvatarUploadResponse{
		User: toProtoUserSelf(user),
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

func (h *UserHandler) InitiateSupportAttachmentUpload(ctx context.Context, req *connect.Request[userv1.InitiateSupportAttachmentUploadRequest]) (*connect.Response[userv1.InitiateSupportAttachmentUploadResponse], error) {
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return nil, errutil.ErrUnauthenticated
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errutil.ErrUnauthenticated
	}

	mediaKind, err := supportAttachmentKindToString(ctx, req.Msg.MediaKind)
	if err != nil {
		return nil, err
	}
	uploadID, uploadURL, headers, expiresAt, err := h.service.InitiateSupportAttachmentUpload(
		ctx,
		userID,
		req.Msg.Filename,
		req.Msg.FileSize,
		req.Msg.ContentType,
		mediaKind,
	)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.InitiateSupportAttachmentUploadResponse{
		UploadId:  uploadID,
		UploadUrl: uploadURL,
		Headers:   headers,
		ExpiresAt: expiresAt,
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

func (h *UserHandler) ConfirmSupportAttachmentUpload(ctx context.Context, req *connect.Request[userv1.ConfirmSupportAttachmentUploadRequest]) (*connect.Response[userv1.ConfirmSupportAttachmentUploadResponse], error) {
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return nil, errutil.ErrUnauthenticated
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errutil.ErrUnauthenticated
	}

	attachment, err := h.service.ConfirmSupportAttachmentUpload(ctx, userID, req.Msg.UploadId, req.Msg.Etag)
	if err != nil {
		return nil, err
	}

	resp := connect.NewResponse(&userv1.ConfirmSupportAttachmentUploadResponse{
		Attachment: toProtoSupportAttachment(attachment),
	})
	h.setMediaTokenCookie(resp)
	return resp, nil
}

func (h *UserHandler) CreateSupportTicket(ctx context.Context, req *connect.Request[userv1.CreateSupportTicketRequest]) (*connect.Response[userv1.CreateSupportTicketResponse], error) {
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return nil, errutil.ErrUnauthenticated
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errutil.ErrUnauthenticated
	}

	attachments := make([]*models.SupportAttachmentPayload, 0, len(req.Msg.Attachments))
	for _, attachment := range req.Msg.Attachments {
		converted, err := supportAttachmentFromProto(ctx, attachment)
		if err != nil {
			return nil, err
		}
		attachments = append(attachments, converted)
	}

	ticket, err := h.service.CreateSupportTicket(
		ctx,
		userID,
		req.Msg.Title,
		req.Msg.Description,
		attachments,
		req.Msg.AppVersion,
		req.Msg.Platform,
		req.Msg.Locale,
		req.Msg.EntryPoint,
	)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.CreateSupportTicketResponse{
		TicketId:  ticket.ID.String(),
		Success:   true,
		CreatedAt: ticket.CreatedAt.Unix(),
	}), nil
}

func supportAttachmentKindToString(ctx context.Context, kind userv1.SupportAttachmentKind) (string, error) {
	switch kind {
	case userv1.SupportAttachmentKind_SUPPORT_ATTACHMENT_KIND_IMAGE:
		return models.SupportAttachmentKindImage, nil
	case userv1.SupportAttachmentKind_SUPPORT_ATTACHMENT_KIND_VIDEO:
		return models.SupportAttachmentKindVideo, nil
	default:
		return "", errutil.NewInvalidArgumentError(ctx, "invalid media_kind", map[string]string{"mediaKind": "must be image or video"})
	}
}

func supportAttachmentKindFromString(kind string) userv1.SupportAttachmentKind {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case models.SupportAttachmentKindImage:
		return userv1.SupportAttachmentKind_SUPPORT_ATTACHMENT_KIND_IMAGE
	case models.SupportAttachmentKindVideo:
		return userv1.SupportAttachmentKind_SUPPORT_ATTACHMENT_KIND_VIDEO
	default:
		return userv1.SupportAttachmentKind_SUPPORT_ATTACHMENT_KIND_UNSPECIFIED
	}
}

func toProtoSupportAttachment(attachment *models.SupportAttachmentPayload) *userv1.SupportAttachment {
	if attachment == nil {
		return nil
	}
	return &userv1.SupportAttachment{
		MediaUrl:    attachment.MediaURL,
		MediaKind:   supportAttachmentKindFromString(attachment.MediaKind),
		ContentType: attachment.ContentType,
		Filename:    attachment.Filename,
		FileSize:    attachment.FileSize,
	}
}

func supportAttachmentFromProto(ctx context.Context, attachment *userv1.SupportAttachment) (*models.SupportAttachmentPayload, error) {
	if attachment == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "attachment is required", map[string]string{"attachments": "attachment cannot be null"})
	}
	mediaKind, err := supportAttachmentKindToString(ctx, attachment.MediaKind)
	if err != nil {
		return nil, err
	}
	return &models.SupportAttachmentPayload{
		MediaURL:    attachment.MediaUrl,
		MediaKind:   mediaKind,
		ContentType: attachment.ContentType,
		Filename:    attachment.Filename,
		FileSize:    attachment.FileSize,
	}, nil
}
