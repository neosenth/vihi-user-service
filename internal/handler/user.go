package handler

import (
	"context"
	"math"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
)

// UserHandler implements the UserService gRPC service.
// It coordinates between the incoming transport layer (ConnectRPC) and the internal business logic (service layer).
type UserHandler struct {
	service *service.UserService
	config  *config.Config
}

// NewUserHandler creates a new instance of UserHandler with the provided service and configuration.
func NewUserHandler(service *service.UserService, cfg *config.Config) *UserHandler {
	return &UserHandler{
		service: service,
		config:  cfg,
	}
}

// User CRUD operations

// CreateUser handles the registration of a new user in the system.
// It takes user credentials and returns the created user profile.
func (h *UserHandler) CreateUser(ctx context.Context, req *connect.Request[userv1.CreateUserRequest]) (*connect.Response[userv1.CreateUserResponse], error) {
	user, err := h.service.CreateUser(ctx, req.Msg.Username, req.Msg.Email, req.Msg.Password, req.Msg.Phone)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.CreateUserResponse{
		User: toProtoUser(user),
	}), nil
}

// GetUser retrieves a single user profile by their unique identifier.
func (h *UserHandler) GetUser(ctx context.Context, req *connect.Request[userv1.GetUserRequest]) (*connect.Response[userv1.GetUserResponse], error) {
	id, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"id": "must be a valid UUID"})
	}

	user, err := h.service.GetUser(ctx, id)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.GetUserResponse{
		User: toProtoUser(user),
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
	if req.Msg.Email != nil {
		user.Email = *req.Msg.Email
	}
	if req.Msg.Phone != nil {
		user.Phone = req.Msg.Phone
	}
	if req.Msg.AvatarUrl != nil {
		user.AvatarURL = req.Msg.AvatarUrl
	}
	if req.Msg.Bio != nil {
		user.Bio = req.Msg.Bio
	}

	updatedUser, err := h.service.UpdateUser(ctx, user)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.UpdateUserResponse{
		User: toProtoUser(updatedUser),
	}), nil
}

// DeleteUser permanently removes a user from the system.
func (h *UserHandler) DeleteUser(ctx context.Context, req *connect.Request[userv1.DeleteUserRequest]) (*connect.Response[userv1.DeleteUserResponse], error) {
	id, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"id": "must be a valid UUID"})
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
	pageSize := int32(h.config.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}

	if pageSize > int32(h.config.MaxPageSize) {
		pageSize = int32(h.config.MaxPageSize)
	}

	limit := int(pageSize)
	offset := int((page - 1) * pageSize)

	users, total, err := h.service.ListUsers(ctx, limit, offset)
	if err != nil {
		return nil, err
	}

	protoUsers := make([]*userv1.User, len(users))
	for i, u := range users {
		protoUsers[i] = toProtoUser(u)
	}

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

	return connect.NewResponse(&userv1.AuthenticateResponse{
		User:         toProtoUser(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
	}), nil
}

// RefreshToken issues a new access token using a valid refresh token.
func (h *UserHandler) RefreshToken(ctx context.Context, req *connect.Request[userv1.RefreshTokenRequest]) (*connect.Response[userv1.RefreshTokenResponse], error) {
	accessToken, refreshToken, expiresAt, err := h.service.RefreshToken(ctx, req.Msg.RefreshToken)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.RefreshTokenResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt.Unix(),
	}), nil
}

// ValidateToken checks if a given access token is currently valid.
func (h *UserHandler) ValidateToken(ctx context.Context, req *connect.Request[userv1.ValidateTokenRequest]) (*connect.Response[userv1.ValidateTokenResponse], error) {
	userID, expiresAt, err := h.service.ValidateToken(ctx, req.Msg.Token)
	if err != nil {
		return connect.NewResponse(&userv1.ValidateTokenResponse{
			Valid: false,
		}), nil
	}

	return connect.NewResponse(&userv1.ValidateTokenResponse{
		Valid:     true,
		UserId:    userID.String(),
		ExpiresAt: expiresAt.Unix(),
	}), nil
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

// FollowUser establishes a follow relationship between two users.
func (h *UserHandler) FollowUser(ctx context.Context, req *connect.Request[userv1.FollowUserRequest]) (*connect.Response[userv1.FollowUserResponse], error) {
	followerID, err := uuid.Parse(req.Msg.FollowerId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid follower id format", map[string]string{"followerId": "must be a valid UUID"})
	}
	followingID, err := uuid.Parse(req.Msg.FollowingId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid following id format", map[string]string{"followingId": "must be a valid UUID"})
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
	followerID, err := uuid.Parse(req.Msg.FollowerId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid follower id format", map[string]string{"followerId": "must be a valid UUID"})
	}
	followingID, err := uuid.Parse(req.Msg.FollowingId)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid following id format", map[string]string{"followingId": "must be a valid UUID"})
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
	pageSize := int32(h.config.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}

	if pageSize > int32(h.config.MaxPageSize) {
		pageSize = int32(h.config.MaxPageSize)
	}

	limit := int(pageSize)
	offset := int((page - 1) * pageSize)

	users, total, err := h.service.GetFollowers(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}

	protoUsers := make([]*userv1.User, len(users))
	for i, u := range users {
		protoUsers[i] = toProtoUser(u)
	}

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
	pageSize := int32(h.config.DefaultPageSize)
	if req.Msg.Pagination != nil {
		if req.Msg.Pagination.Page > 0 {
			page = req.Msg.Pagination.Page
		}
		if req.Msg.Pagination.PageSize > 0 {
			pageSize = req.Msg.Pagination.PageSize
		}
	}

	if pageSize > int32(h.config.MaxPageSize) {
		pageSize = int32(h.config.MaxPageSize)
	}

	limit := int(pageSize)
	offset := int((page - 1) * pageSize)

	users, total, err := h.service.GetFollowing(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}

	protoUsers := make([]*userv1.User, len(users))
	for i, u := range users {
		protoUsers[i] = toProtoUser(u)
	}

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

// toProtoUser converts an internal User model to its Protobuf representation.
func toProtoUser(u *models.User) *userv1.User {
	if u == nil {
		return nil
	}
	p := &userv1.User{
		Id:            u.ID.String(),
		Username:      u.Username,
		Email:         u.Email,
		EmailVerified: u.EmailVerified,
		PhoneVerified: u.PhoneVerified,
		CreatedAt:     u.CreatedAt.Unix(),
		UpdatedAt:     u.UpdatedAt.Unix(),
	}
	if u.Phone != nil {
		p.Phone = *u.Phone
	}
	if u.AvatarURL != nil {
		p.AvatarUrl = *u.AvatarURL
	}
	if u.Bio != nil {
		p.Bio = *u.Bio
	}
	return p
}
