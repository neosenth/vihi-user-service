package handler

import (
	"context"
	"math"
	"strings"
	"time"

	"connectrpc.com/connect"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/presence"
	"vihi-user-service/internal/service"
	"vihi-user-service/pkg/errutil"
)

// InternalUserServiceHandler implements the InternalUserService RPC handlers.
type InternalUserServiceHandler struct {
	service         *service.UserService
	presenceService *presence.Service
	config          *config.Config
	appPolicy       *service.AppUpdatePolicyService
}

// NewInternalUserServiceHandler creates a new internal user service handler.
func NewInternalUserServiceHandler(
	svc *service.UserService,
	presenceService *presence.Service,
	cfg *config.Config,
	appPolicy *service.AppUpdatePolicyService,
) *InternalUserServiceHandler {
	return &InternalUserServiceHandler{
		service:         svc,
		presenceService: presenceService,
		config:          cfg,
		appPolicy:       appPolicy,
	}
}

// GetAppUpdatePolicies returns all per-platform app update policies (admin-service).
func (h *InternalUserServiceHandler) GetAppUpdatePolicies(ctx context.Context, req *connect.Request[userv1.GetAppUpdatePoliciesRequest]) (*connect.Response[userv1.GetAppUpdatePoliciesResponse], error) {
	policies, err := h.appPolicy.List(ctx)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	out := make([]*userv1.AppUpdatePolicy, 0, len(policies))
	for _, p := range policies {
		out = append(out, appUpdatePolicyToProto(p))
	}
	return connect.NewResponse(&userv1.GetAppUpdatePoliciesResponse{Policies: out}), nil
}

// UpsertAppUpdatePolicy creates/updates one platform's policy (admin-service).
func (h *InternalUserServiceHandler) UpsertAppUpdatePolicy(ctx context.Context, req *connect.Request[userv1.UpsertAppUpdatePolicyRequest]) (*connect.Response[userv1.UpsertAppUpdatePolicyResponse], error) {
	in := req.Msg.GetPolicy()
	platform := strings.ToLower(strings.TrimSpace(in.GetPlatform()))
	if platform != "ios" && platform != "android" {
		return nil, errutil.NewInvalidArgumentError(ctx, "platform must be ios or android", nil)
	}
	var updatedBy string
	if c := req.Msg.GetContext(); c != nil {
		updatedBy = c.GetActorEmail()
	}
	saved, err := h.appPolicy.Upsert(ctx, &models.AppUpdatePolicy{
		Platform:    platform,
		MinBuild:    in.GetMinBuild(),
		LatestBuild: in.GetLatestBuild(),
		ForceUpdate: in.GetForceUpdate(),
		UpdatedBy:   updatedBy,
	})
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.UpsertAppUpdatePolicyResponse{Policy: appUpdatePolicyToProto(saved)}), nil
}

func appUpdatePolicyToProto(p *models.AppUpdatePolicy) *userv1.AppUpdatePolicy {
	if p == nil {
		return nil
	}
	return &userv1.AppUpdatePolicy{
		Platform:    p.Platform,
		MinBuild:    p.MinBuild,
		LatestBuild: p.LatestBuild,
		ForceUpdate: p.ForceUpdate,
		UpdatedAt:   p.UpdatedAt.Unix(),
		UpdatedBy:   p.UpdatedBy,
	}
}

// Ensure we implement the interface.
var _ userv1connect.InternalUserServiceHandler = (*InternalUserServiceHandler)(nil)

// ValidateToken validates a JWT token (called by Gateway for auth).
func (h *InternalUserServiceHandler) ValidateToken(
	ctx context.Context,
	req *connect.Request[userv1.ValidateTokenRequest],
) (*connect.Response[userv1.ValidateTokenResponse], error) {
	userID, username, role, expiresAt, deletionPending, deletionScheduledAt, err := h.service.ValidateToken(ctx, req.Msg.Token)
	if err != nil {
		return connect.NewResponse(&userv1.ValidateTokenResponse{
			Valid: false,
		}), nil
	}

	var deletionScheduledAtUnix int64
	if deletionScheduledAt != nil {
		deletionScheduledAtUnix = deletionScheduledAt.Unix()
	}

	return connect.NewResponse(&userv1.ValidateTokenResponse{
		Valid:               true,
		UserId:              userID.String(),
		Username:            username,
		Role:                role,
		ExpiresAt:           expiresAt.Unix(),
		DeletionPending:     deletionPending,
		DeletionScheduledAt: deletionScheduledAtUnix,
	}), nil
}

// GetUser retrieves full user details by ID (service-to-service only).
// Returns full User (including phone, email, role) for internal callers.
func (h *InternalUserServiceHandler) GetUser(
	ctx context.Context,
	req *connect.Request[userv1.GetUserRequest],
) (*connect.Response[userv1.InternalGetUserResponse], error) {
	id, err := uuid.Parse(req.Msg.Id)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"id": "must be a valid UUID"})
	}

	// Internal call: no requester ID (nil), so no block check from a user perspective
	user, err := h.service.GetUserWithBlockCheck(ctx, id, nil)
	if err != nil {
		return nil, err
	}

	protoUser := toProtoInternalUser(user)
	populateInternalUserProviderProfile(ctx, h.service, user, protoUser)

	return connect.NewResponse(&userv1.InternalGetUserResponse{
		User: protoUser,
	}), nil
}

// GetUsersBatch returns full user details for multiple IDs (service-to-service only).
// Skips invalid IDs and missing users; returns only found users.
func (h *InternalUserServiceHandler) GetUsersBatch(
	ctx context.Context,
	req *connect.Request[userv1.GetUsersBatchRequest],
) (*connect.Response[userv1.InternalGetUsersBatchResponse], error) {
	if len(req.Msg.Ids) == 0 {
		return connect.NewResponse(&userv1.InternalGetUsersBatchResponse{Users: nil}), nil
	}
	users := make([]*userv1.InternalUser, 0, len(req.Msg.Ids))
	loaded := make([]*models.User, 0, len(req.Msg.Ids))
	for _, idStr := range req.Msg.Ids {
		if idStr == "" {
			continue
		}
		id, err := uuid.Parse(idStr)
		if err != nil {
			continue
		}
		user, err := h.service.GetUserWithBlockCheck(ctx, id, nil)
		if err != nil {
			continue
		}
		users = append(users, toProtoInternalUser(user))
		loaded = append(loaded, user)
	}
	populateInternalUserProviderProfiles(ctx, h.service, loaded, users)
	return connect.NewResponse(&userv1.InternalGetUsersBatchResponse{Users: users}), nil
}

// GetUserByUsername retrieves user by username (service-to-service only).
func (h *InternalUserServiceHandler) GetUserByUsername(
	ctx context.Context,
	req *connect.Request[userv1.GetUserByUsernameRequest],
) (*connect.Response[userv1.GetUserByUsernameResponse], error) {
	if req.Msg.Username == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "username is required", map[string]string{"username": "required"})
	}
	user, err := h.service.GetUserByUsername(ctx, req.Msg.Username)
	if err != nil {
		return nil, err
	}
	protoUser := toPublicUser(user)
	populatePublicUserProviderProfile(ctx, h.service, user, protoUser)
	return connect.NewResponse(&userv1.GetUserByUsernameResponse{
		User: protoUser,
	}), nil
}

func (h *InternalUserServiceHandler) GetProfileSharePreview(
	ctx context.Context,
	req *connect.Request[userv1.GetProfileSharePreviewRequest],
) (*connect.Response[userv1.GetProfileSharePreviewResponse], error) {
	resp, err := buildProfileSharePreview(ctx, h.service, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

// SearchUsers searches users by query (service-to-service only).
func (h *InternalUserServiceHandler) SearchUsers(
	ctx context.Context,
	req *connect.Request[userv1.SearchUsersRequest],
) (*connect.Response[userv1.SearchUsersResponse], error) {
	if req.Msg.Query == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "query is required", map[string]string{"query": "required"})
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
	users, total, err := h.service.SearchUsers(ctx, req.Msg.Query, int(pageSize), int(offset))
	if err != nil {
		return nil, err
	}
	protoUsers := make([]*userv1.PublicUser, len(users))
	for i, u := range users {
		protoUsers[i] = toPublicUser(u)
	}
	populatePublicUserProviderProfiles(ctx, h.service, users, protoUsers)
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

func (h *InternalUserServiceHandler) VerifyPasswordForStaff(
	ctx context.Context,
	req *connect.Request[userv1.VerifyPasswordForStaffRequest],
) (*connect.Response[userv1.VerifyPasswordForStaffResponse], error) {
	user, failureReason, err := h.service.VerifyPasswordForStaff(ctx, req.Msg.GetEmail(), req.Msg.GetPassword())
	if err != nil {
		return connect.NewResponse(&userv1.VerifyPasswordForStaffResponse{
			Success:       false,
			FailureReason: failureReason,
		}), nil
	}
	return connect.NewResponse(&userv1.VerifyPasswordForStaffResponse{
		Success: true,
		User:    toProtoInternalUser(user),
	}), nil
}

func (h *InternalUserServiceHandler) ListUsersForStaff(
	ctx context.Context,
	req *connect.Request[userv1.ListUsersForStaffRequest],
) (*connect.Response[userv1.ListUsersForStaffResponse], error) {
	page, pageSize := h.internalPagination(req.Msg.GetPagination())
	offset := int((page - 1) * pageSize)
	role, err := roleFromProtoForStaff(req.Msg.GetRole(), true)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid role", nil)
	}
	var banned *bool
	if req.Msg.Banned != nil {
		v := req.Msg.GetBanned()
		banned = &v
	}
	var deletionPending *bool
	if req.Msg.DeletionPending != nil {
		v := req.Msg.GetDeletionPending()
		deletionPending = &v
	}
	users, total, err := h.service.ListUsersForStaff(ctx, req.Msg.GetQuery(), role, banned, deletionPending, int(pageSize), offset)
	if err != nil {
		return nil, err
	}
	out := make([]*userv1.InternalUser, len(users))
	for i, user := range users {
		out[i] = toProtoInternalUser(user)
	}
	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))
	return connect.NewResponse(&userv1.ListUsersForStaffResponse{
		Users: out,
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

func (h *InternalUserServiceHandler) SetUserRole(
	ctx context.Context,
	req *connect.Request[userv1.SetUserRoleRequest],
) (*connect.Response[userv1.SetUserRoleResponse], error) {
	id, err := uuid.Parse(req.Msg.GetUserId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	role, err := roleFromProtoForStaff(req.Msg.GetNewRole(), false)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid role", nil)
	}
	user, err := h.service.UpdateUserRole(ctx, id, role)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&userv1.SetUserRoleResponse{Success: true, User: toProtoInternalUser(user)}), nil
}

func (h *InternalUserServiceHandler) SetUserBanState(
	ctx context.Context,
	req *connect.Request[userv1.SetUserBanStateRequest],
) (*connect.Response[userv1.SetUserBanStateResponse], error) {
	id, err := uuid.Parse(req.Msg.GetUserId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	var user *models.User
	if req.Msg.GetBanned() {
		actorID, err := actorIDFromStaffContext(req.Msg.GetContext())
		if err != nil {
			return nil, err
		}
		var until *time.Time
		if req.Msg.GetBanUntil() > 0 {
			t := time.Unix(req.Msg.GetBanUntil(), 0)
			until = &t
		}
		user, err = h.service.BanUser(ctx, id, actorID, req.Msg.GetReason(), until)
	} else {
		user, err = h.service.UnbanUser(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&userv1.SetUserBanStateResponse{Success: true, User: toProtoInternalUser(user)}), nil
}

func (h *InternalUserServiceHandler) RevokeUserSessionsForStaff(
	ctx context.Context,
	req *connect.Request[userv1.RevokeUserSessionsForStaffRequest],
) (*connect.Response[userv1.RevokeUserSessionsForStaffResponse], error) {
	id, err := uuid.Parse(req.Msg.GetUserId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	var currentSessionID *uuid.UUID
	if req.Msg.GetCurrentSessionId() != "" {
		parsed, err := uuid.Parse(req.Msg.GetCurrentSessionId())
		if err != nil {
			return nil, errutil.NewInvalidArgumentError(ctx, "invalid current session id format", nil)
		}
		currentSessionID = &parsed
	}
	count, err := h.service.RevokeAllSessions(ctx, id, req.Msg.GetExcludeCurrent(), currentSessionID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&userv1.RevokeUserSessionsForStaffResponse{Success: true, RevokedCount: count}), nil
}

func (h *InternalUserServiceHandler) GetUserStatsForStaff(
	ctx context.Context,
	req *connect.Request[userv1.GetUserStatsForStaffRequest],
) (*connect.Response[userv1.GetUserStatsForStaffResponse], error) {
	totalUsers, newUsers24h, bannedUsers, err := h.service.StatsForStaff(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&userv1.GetUserStatsForStaffResponse{
		TotalUsers:   totalUsers,
		NewUsers_24H: newUsers24h,
		BannedUsers:  bannedUsers,
	}), nil
}

// GetFollowers returns users following the given user_id (service-to-service only).
func (h *InternalUserServiceHandler) GetFollowers(
	ctx context.Context,
	req *connect.Request[userv1.GetFollowersRequest],
) (*connect.Response[userv1.GetFollowersResponse], error) {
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
	protoUsers := make([]*userv1.PublicUser, len(users))
	for i, u := range users {
		protoUsers[i] = toPublicUser(u)
	}
	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))
	return connect.NewResponse(&userv1.GetFollowersResponse{
		Followers: protoUsers,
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

// GetFollowing returns users whom the given user_id is following (service-to-service only).
func (h *InternalUserServiceHandler) GetFollowing(
	ctx context.Context,
	req *connect.Request[userv1.GetFollowingRequest],
) (*connect.Response[userv1.GetFollowingResponse], error) {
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
	protoUsers := make([]*userv1.PublicUser, len(users))
	for i, u := range users {
		protoUsers[i] = toPublicUser(u)
	}
	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))
	return connect.NewResponse(&userv1.GetFollowingResponse{
		Following: protoUsers,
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

func (h *InternalUserServiceHandler) BatchGetFollowRelationships(
	ctx context.Context,
	req *connect.Request[userv1.BatchGetFollowRelationshipsRequest],
) (*connect.Response[userv1.BatchGetFollowRelationshipsResponse], error) {
	viewerID, err := uuid.Parse(strings.TrimSpace(req.Msg.GetViewerId()))
	if err != nil || viewerID == uuid.Nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid viewer id format", map[string]string{"viewerId": "must be a valid UUID"})
	}
	if len(req.Msg.GetTargetUserIds()) == 0 {
		return connect.NewResponse(&userv1.BatchGetFollowRelationshipsResponse{Relationships: nil}), nil
	}

	const maxIDs = 200
	targets := req.Msg.GetTargetUserIds()
	if len(targets) > maxIDs {
		targets = targets[:maxIDs]
	}

	parsedIDs := make([]uuid.UUID, 0, len(targets))
	seen := make(map[uuid.UUID]struct{}, len(targets))
	for _, rawID := range targets {
		id, parseErr := uuid.Parse(strings.TrimSpace(rawID))
		if parseErr != nil || id == uuid.Nil {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		parsedIDs = append(parsedIDs, id)
	}
	if len(parsedIDs) == 0 {
		return connect.NewResponse(&userv1.BatchGetFollowRelationshipsResponse{Relationships: nil}), nil
	}

	relationships, err := h.service.GetFollowRelationshipBatch(ctx, viewerID, parsedIDs)
	if err != nil {
		return nil, err
	}

	out := make([]*userv1.FollowRelationship, 0, len(parsedIDs))
	for _, userID := range parsedIDs {
		rel := relationships[userID]
		out = append(out, &userv1.FollowRelationship{
			UserId:        userID.String(),
			IsFollowing:   rel.IsFollowing || userID == viewerID,
			FollowsViewer: rel.FollowsViewer || userID == viewerID,
		})
	}
	return connect.NewResponse(&userv1.BatchGetFollowRelationshipsResponse{
		Relationships: out,
	}), nil
}

func (h *InternalUserServiceHandler) GetPresenceEntries(
	ctx context.Context,
	req *connect.Request[userv1.GetPresenceEntriesRequest],
) (*connect.Response[userv1.GetPresenceEntriesResponse], error) {
	presenceService, err := presenceServiceOrError(ctx, h.presenceService)
	if err != nil {
		return nil, err
	}
	userIDs, err := parsePresenceUserIDs(req.Msg.GetUserIds())
	if err != nil {
		return nil, err
	}
	entries, err := presenceService.GetRawPresenceEntries(ctx, userIDs)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}

	protoEntries := make([]*userv1.PresenceEntry, 0, len(entries))
	for _, entry := range entries {
		protoEntries = append(protoEntries, presenceEntryToProto(entry))
	}
	return connect.NewResponse(&userv1.GetPresenceEntriesResponse{
		Entries: protoEntries,
	}), nil
}

func (h *InternalUserServiceHandler) GetBlockStatus(
	ctx context.Context,
	req *connect.Request[userv1.GetBlockStatusRequest],
) (*connect.Response[userv1.GetBlockStatusResponse], error) {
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
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	return connect.NewResponse(resp), nil
}

func (h *InternalUserServiceHandler) BatchGetBlockStatuses(
	ctx context.Context,
	req *connect.Request[userv1.BatchGetBlockStatusesRequest],
) (*connect.Response[userv1.BatchGetBlockStatusesResponse], error) {
	requesterID, err := uuid.Parse(req.Msg.GetRequesterId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid requester id format", map[string]string{"requesterId": "must be a valid UUID"})
	}
	targetIDs := make([]uuid.UUID, 0, len(req.Msg.GetTargetUserIds()))
	for _, rawID := range req.Msg.GetTargetUserIds() {
		targetID, parseErr := uuid.Parse(rawID)
		if parseErr != nil {
			continue
		}
		targetIDs = append(targetIDs, targetID)
	}
	blockedMap, err := h.service.GetBlockedMap(ctx, requesterID, targetIDs)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	entries := make([]*userv1.BlockStatusEntry, 0, len(targetIDs))
	for _, targetID := range targetIDs {
		entries = append(entries, &userv1.BlockStatusEntry{
			TargetUserId: targetID.String(),
			Blocked:      blockedMap[targetID],
		})
	}
	return connect.NewResponse(&userv1.BatchGetBlockStatusesResponse{Entries: entries}), nil
}

// ListProvidersForService returns LIVE providers who offer an active package
// for the subcategory (beauty-pivot catalog; service-to-service). Soft-paused
// pros are included with accepting_bookings=false — visible, not bookable.
func (h *InternalUserServiceHandler) ListProvidersForService(
	ctx context.Context,
	req *connect.Request[userv1.ListProvidersForServiceRequest],
) (*connect.Response[userv1.ListProvidersForServiceResponse], error) {
	subcategoryID := strings.TrimSpace(req.Msg.GetSubcategoryId())
	if subcategoryID == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "subcategory_id is required", map[string]string{"subcategoryId": "required"})
	}
	page, pageSize := h.internalPagination(req.Msg.GetPagination())
	offset := int((page - 1) * pageSize)
	offers, total, err := h.service.ListProvidersForService(
		ctx, subcategoryID, req.Msg.GetLat(), req.Msg.GetLng(), int(req.Msg.GetRadiusKm()), int(pageSize), offset,
	)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	users := make([]*models.User, len(offers))
	protoUsers := make([]*userv1.PublicUser, len(offers))
	for i, o := range offers {
		users[i] = o.User
		protoUsers[i] = toPublicUser(o.User)
	}
	populatePublicUserProviderProfiles(ctx, h.service, users, protoUsers)
	out := make([]*userv1.InternalProviderOffer, len(offers))
	for i, o := range offers {
		out[i] = &userv1.InternalProviderOffer{
			Provider:   protoUsers[i],
			Package:    toProtoServicePackage(o.Package),
			DistanceKm: o.DistanceKm,
		}
	}
	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))
	return connect.NewResponse(&userv1.ListProvidersForServiceResponse{
		Offers: out,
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

// ListNearbyProviders returns LIVE providers near a point (service-agnostic) for
// the Home "Top pros near you" rail. booking-service layers ratings + completed
// jobs and resolves subcategory ids to display names.
func (h *InternalUserServiceHandler) ListNearbyProviders(
	ctx context.Context,
	req *connect.Request[userv1.ListNearbyProvidersRequest],
) (*connect.Response[userv1.ListNearbyProvidersResponse], error) {
	results, err := h.service.ListNearbyProviders(
		ctx, req.Msg.GetLat(), req.Msg.GetLng(), int(req.Msg.GetRadiusKm()), int(req.Msg.GetLimit()),
	)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	users := make([]*models.User, len(results))
	protoUsers := make([]*userv1.PublicUser, len(results))
	for i, r := range results {
		users[i] = r.User
		protoUsers[i] = toPublicUser(r.User)
	}
	populatePublicUserProviderProfiles(ctx, h.service, users, protoUsers)
	out := make([]*userv1.NearbyProvider, len(results))
	for i, r := range results {
		out[i] = &userv1.NearbyProvider{
			Provider:          protoUsers[i],
			DistanceKm:        r.DistanceKm,
			TopServiceNames:   r.ServiceNames,
			TopSubcategoryIds: r.SubcategoryIDs,
		}
	}
	return connect.NewResponse(&userv1.ListNearbyProvidersResponse{Providers: out}), nil
}

// CheckBookingAddress resolves a client's saved address and reports whether it
// is serviceable, so booking-service can snapshot the address + enforce
// serviceability server-side on CreateBooking (service-to-service).
func (h *InternalUserServiceHandler) CheckBookingAddress(
	ctx context.Context,
	req *connect.Request[userv1.CheckBookingAddressRequest],
) (*connect.Response[userv1.CheckBookingAddressResponse], error) {
	userID, err := uuid.Parse(strings.TrimSpace(req.Msg.GetUserId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	addressID, err := uuid.Parse(strings.TrimSpace(req.Msg.GetAddressId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid address id format", map[string]string{"addressId": "must be a valid UUID"})
	}
	// provider_id is optional; when present we ALSO enforce that provider's radius.
	providerID := uuid.Nil
	if pid := strings.TrimSpace(req.Msg.GetProviderId()); pid != "" {
		providerID, err = uuid.Parse(pid)
		if err != nil {
			return nil, errutil.NewInvalidArgumentError(ctx, "invalid provider id format", map[string]string{"providerId": "must be a valid UUID"})
		}
	}
	addr, result, err := h.service.CheckBookingAddress(ctx, userID, addressID, providerID)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	resp := &userv1.CheckBookingAddressResponse{
		Address:  toProtoClientAddress(addr),
		Serviced: result.Serviced,
		City:     result.City,
		AreaId:   result.AreaID,
	}
	if !result.Serviced {
		switch {
		case result.ProviderOutside:
			resp.Message = "This professional doesn't cover this address"
		case result.City != "":
			resp.Message = "We're not in " + result.City + " yet"
		default:
			resp.Message = "We're not in your area yet"
		}
	}
	return connect.NewResponse(resp), nil
}

// GetProviderStorefront returns a provider's public profile + active service
// packages for the storefront (service-to-service).
func (h *InternalUserServiceHandler) GetProviderStorefront(
	ctx context.Context,
	req *connect.Request[userv1.GetProviderStorefrontRequest],
) (*connect.Response[userv1.GetProviderStorefrontResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetProviderId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid provider id format", map[string]string{"providerId": "must be a valid UUID"})
	}
	user, packages, err := h.service.GetProviderStorefront(ctx, id)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	protoUser := toPublicUser(user)
	populatePublicUserProviderProfile(ctx, h.service, user, protoUser)
	protoPkgs := make([]*userv1.ServicePackage, len(packages))
	for i, p := range packages {
		protoPkgs[i] = toProtoServicePackage(p)
	}
	return connect.NewResponse(&userv1.GetProviderStorefrontResponse{
		Provider: protoUser,
		Packages: protoPkgs,
	}), nil
}

// StaffListProviders lists/searches provider profiles for the admin moderation
// console (service-to-service; admin-service only).
func (h *InternalUserServiceHandler) StaffListProviders(
	ctx context.Context,
	req *connect.Request[userv1.StaffListProvidersRequest],
) (*connect.Response[userv1.StaffListProvidersResponse], error) {
	page, pageSize := h.internalPagination(req.Msg.GetPagination())
	offset := int((page - 1) * pageSize)
	statusFilter := staffStatusFilterToDB(req.Msg.GetStatusFilter())
	rows, total, err := h.service.StaffListProviders(ctx, req.Msg.GetQuery(), statusFilter, int(pageSize), offset)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	out := make([]*userv1.StaffProviderSummary, 0, len(rows))
	for i := range rows {
		out = append(out, toProtoStaffProviderSummary(&rows[i]))
	}
	totalPages := int32(math.Ceil(float64(total) / float64(pageSize)))
	return connect.NewResponse(&userv1.StaffListProvidersResponse{
		Providers: out,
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

// StaffGetProvider returns one provider summary for the moderation console.
func (h *InternalUserServiceHandler) StaffGetProvider(
	ctx context.Context,
	req *connect.Request[userv1.StaffGetProviderRequest],
) (*connect.Response[userv1.StaffGetProviderResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetUserId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	row, err := h.service.StaffGetProvider(ctx, id)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.StaffGetProviderResponse{
		Provider: toProtoStaffProviderSummary(row),
	}), nil
}

// StaffModerateProvider approves/suspends/reinstates a provider profile and
// returns the updated summary (admin-service only).
func (h *InternalUserServiceHandler) StaffModerateProvider(
	ctx context.Context,
	req *connect.Request[userv1.StaffModerateProviderRequest],
) (*connect.Response[userv1.StaffModerateProviderResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetUserId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	row, err := h.service.StaffModerateProvider(ctx, id, req.Msg.GetAction(), req.Msg.GetReason())
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.StaffModerateProviderResponse{
		Provider: toProtoStaffProviderSummary(row),
	}), nil
}

// StaffSetAcceptingBookings flips a provider's real-time availability from the
// admin console and returns the updated summary (admin-service only).
func (h *InternalUserServiceHandler) StaffSetAcceptingBookings(
	ctx context.Context,
	req *connect.Request[userv1.StaffSetAcceptingBookingsRequest],
) (*connect.Response[userv1.StaffSetAcceptingBookingsResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetUserId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	row, err := h.service.StaffSetAcceptingBookings(ctx, id, req.Msg.GetAcceptingBookings())
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.StaffSetAcceptingBookingsResponse{
		Provider: toProtoStaffProviderSummary(row),
	}), nil
}

// StaffListProviderPackages returns all (active + inactive) service packages for
// a target provider so admins can manage them (admin-service only).
func (h *InternalUserServiceHandler) StaffListProviderPackages(
	ctx context.Context,
	req *connect.Request[userv1.StaffListProviderPackagesRequest],
) (*connect.Response[userv1.StaffListProviderPackagesResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetUserId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	packages, err := h.service.ListMyServicePackages(ctx, id)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	protoPackages := make([]*userv1.ServicePackage, 0, len(packages))
	for _, pkg := range packages {
		protoPackages = append(protoPackages, toProtoServicePackage(pkg))
	}
	return connect.NewResponse(&userv1.StaffListProviderPackagesResponse{
		Packages: protoPackages,
	}), nil
}

// StaffUpsertServicePackage creates or updates a service package on behalf of a
// target provider (admin-service only). The package's provider is forced to the
// target user_id; the same validation as the self-service path applies.
func (h *InternalUserServiceHandler) StaffUpsertServicePackage(
	ctx context.Context,
	req *connect.Request[userv1.StaffUpsertServicePackageRequest],
) (*connect.Response[userv1.StaffUpsertServicePackageResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetUserId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	in := req.Msg.GetServicePackage()
	if in == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "service_package is required", map[string]string{"service_package": "required"})
	}
	pkg := &models.ServicePackage{
		CategoryID:      in.GetCategoryId(),
		SubcategoryID:   in.GetSubcategoryId(),
		Title:           in.GetTitle(),
		Description:     in.GetDescription(),
		PriceMinor:      in.GetPriceMinor(),
		Currency:        in.GetCurrency(),
		DurationMinutes: in.GetDurationMinutes(),
		Perks:           in.GetPerks(),
		Active:          in.GetActive(),
		CatalogItemID:   strPtrOrNil(in.GetCatalogItemId()),
	}
	if pkgID := in.GetId(); pkgID != "" {
		parsed, parseErr := uuid.Parse(pkgID)
		if parseErr != nil {
			return nil, errutil.NewInvalidArgumentError(ctx, "invalid package id format", map[string]string{"id": "must be a valid UUID"})
		}
		pkg.ID = parsed
	}
	saved, err := h.service.UpsertServicePackage(ctx, id, pkg)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.StaffUpsertServicePackageResponse{
		ServicePackage: toProtoServicePackage(saved),
	}), nil
}

// StaffDeleteServicePackage removes a service package from a target provider
// (admin-service only).
func (h *InternalUserServiceHandler) StaffDeleteServicePackage(
	ctx context.Context,
	req *connect.Request[userv1.StaffDeleteServicePackageRequest],
) (*connect.Response[userv1.StaffDeleteServicePackageResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetUserId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid user id format", map[string]string{"userId": "must be a valid UUID"})
	}
	if req.Msg.GetPackageId() == "" {
		return nil, errutil.NewInvalidArgumentError(ctx, "package_id is required", map[string]string{"package_id": "required"})
	}
	packageID, err := uuid.Parse(req.Msg.GetPackageId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid package id format", map[string]string{"package_id": "must be a valid UUID"})
	}
	if err := h.service.DeleteServicePackage(ctx, id, packageID); err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.StaffDeleteServicePackageResponse{}), nil
}

// StaffListServedAreas returns every served area (active + inactive) for the
// admin city-card CMS (admin-service only).
func (h *InternalUserServiceHandler) StaffListServedAreas(
	ctx context.Context,
	req *connect.Request[userv1.StaffListServedAreasRequest],
) (*connect.Response[userv1.StaffListServedAreasResponse], error) {
	areas, err := h.service.StaffListServedAreas(ctx)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	protoAreas := make([]*userv1.ServedArea, 0, len(areas))
	for _, a := range areas {
		protoAreas = append(protoAreas, toProtoServedArea(a))
	}
	return connect.NewResponse(&userv1.StaffListServedAreasResponse{Areas: protoAreas}), nil
}

// StaffUpsertServedArea creates or updates a served area (admin city-card CMS).
func (h *InternalUserServiceHandler) StaffUpsertServedArea(
	ctx context.Context,
	req *connect.Request[userv1.StaffUpsertServedAreaRequest],
) (*connect.Response[userv1.StaffUpsertServedAreaResponse], error) {
	in := req.Msg.GetArea()
	if in == nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "area is required", map[string]string{"area": "required"})
	}
	saved, err := h.service.StaffUpsertServedArea(ctx, servedAreaFromProto(in))
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.StaffUpsertServedAreaResponse{Area: toProtoServedArea(saved)}), nil
}

// StaffDeactivateServedArea flips a served area inactive (admin city-card CMS).
func (h *InternalUserServiceHandler) StaffDeactivateServedArea(
	ctx context.Context,
	req *connect.Request[userv1.StaffDeactivateServedAreaRequest],
) (*connect.Response[userv1.StaffDeactivateServedAreaResponse], error) {
	id, err := uuid.Parse(strings.TrimSpace(req.Msg.GetId()))
	if err != nil {
		return nil, errutil.NewInvalidArgumentError(ctx, "invalid served area id format", map[string]string{"id": "must be a valid UUID"})
	}
	saved, err := h.service.StaffDeactivateServedArea(ctx, id)
	if err != nil {
		return nil, errutil.NewConnectError(ctx, err)
	}
	return connect.NewResponse(&userv1.StaffDeactivateServedAreaResponse{Area: toProtoServedArea(saved)}), nil
}

// staffStatusFilterToDB maps the console status filter ("active"/"suspended"/
// "pending"; empty = all) to the DB status string the repository filters on.
// "pending" maps to onboarding (the only non-terminal, non-live state surfaced
// as pending). Unknown values are passed through so a typo simply matches nothing.
func staffStatusFilterToDB(filter string) string {
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "":
		return ""
	case "live", "active", "approved":
		return models.ProviderStatusLive
	case "suspended":
		return models.ProviderStatusSuspended
	case "pending":
		return models.ProviderStatusPendingReview
	case "onboarding":
		return models.ProviderStatusOnboarding
	case "none":
		return models.ProviderStatusNone
	default:
		return strings.TrimSpace(filter)
	}
}

func (h *InternalUserServiceHandler) internalPagination(p *commonv1.PaginationRequest) (int32, int32) {
	page := int32(1)
	pageSize := int32(h.config.Service.DefaultPageSize)
	if p != nil {
		if p.Page > 0 {
			page = p.Page
		}
		if p.PageSize > 0 {
			pageSize = p.PageSize
		}
	}
	if pageSize > int32(h.config.Service.MaxPageSize) {
		pageSize = int32(h.config.Service.MaxPageSize)
	}
	return page, pageSize
}

func roleFromProtoForStaff(role userv1.UserRole, allowUnspecified bool) (string, error) {
	switch role {
	case userv1.UserRole_USER_ROLE_UNSPECIFIED:
		if allowUnspecified {
			return "", nil
		}
	case userv1.UserRole_USER_ROLE_USER:
		return models.RoleUser, nil
	case userv1.UserRole_USER_ROLE_ADMIN:
		return models.RoleAdmin, nil
	case userv1.UserRole_USER_ROLE_SUPER_ADMIN:
		return models.RoleSuperAdmin, nil
	}
	return "", errutil.ErrInvalidArgument
}

func actorIDFromStaffContext(ctx *userv1.StaffActorContext) (uuid.UUID, error) {
	if ctx == nil {
		return uuid.Nil, errutil.ErrInvalidArgument
	}
	actorID := strings.TrimSpace(ctx.GetActorStaffId())
	if actorID == "" {
		actorID = strings.TrimSpace(ctx.GetActorUserId())
	}
	if actorID == "" {
		return uuid.Nil, errutil.ErrInvalidArgument
	}
	return uuid.Parse(actorID)
}
