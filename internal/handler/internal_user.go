package handler

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

// InternalUserServiceHandler implements the InternalUserService RPC handlers.
type InternalUserServiceHandler struct {
	service *service.UserService
	config  *config.Config
}

// NewInternalUserServiceHandler creates a new internal user service handler.
func NewInternalUserServiceHandler(svc *service.UserService, cfg *config.Config) *InternalUserServiceHandler {
	return &InternalUserServiceHandler{
		service: svc,
		config:  cfg,
	}
}

// Ensure we implement the interface.
var _ userv1connect.InternalUserServiceHandler = (*InternalUserServiceHandler)(nil)

// ValidateToken validates a JWT token (called by Gateway for auth).
func (h *InternalUserServiceHandler) ValidateToken(
	ctx context.Context,
	req *connect.Request[userv1.ValidateTokenRequest],
) (*connect.Response[userv1.ValidateTokenResponse], error) {
	userID, username, role, expiresAt, err := h.service.ValidateToken(ctx, req.Msg.Token)
	if err != nil {
		return connect.NewResponse(&userv1.ValidateTokenResponse{
			Valid: false,
		}), nil
	}

	return connect.NewResponse(&userv1.ValidateTokenResponse{
		Valid:     true,
		UserId:    userID.String(),
		Username:  username,
		Role:      role,
		ExpiresAt: expiresAt.Unix(),
	}), nil
}

// GetUser retrieves user details by ID (service-to-service only).
// No requester context; returns PublicUser for internal callers.
func (h *InternalUserServiceHandler) GetUser(
	ctx context.Context,
	req *connect.Request[userv1.GetUserRequest],
) (*connect.Response[userv1.GetUserResponse], error) {
	id, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"id": "must be a valid UUID"})
	}

	// Internal call: no requester ID (nil), so no block check from a user perspective
	user, err := h.service.GetUserWithBlockCheck(ctx, id, nil)
	if err != nil {
		return nil, err
	}

	return connect.NewResponse(&userv1.GetUserResponse{
		User: toPublicUser(user),
	}), nil
}
