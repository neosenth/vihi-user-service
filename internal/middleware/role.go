package middleware

import (
	"context"
	"slices"

	"vihi-user-service/internal/models"

	"connectrpc.com/connect"
)

// Context keys for storing user info
type contextKey string

const (
	UserIDKey        contextKey = "user_id"
	RoleKey          contextKey = "role"
	StreamSessionKey contextKey = "stream_session_id"
)

// GetUserIDFromContext extracts user ID from context
func GetUserIDFromContext(ctx context.Context) string {
	if userID, ok := ctx.Value(UserIDKey).(string); ok {
		return userID
	}
	return ""
}

// GetRoleFromContext extracts role from context
func GetRoleFromContext(ctx context.Context) string {
	if role, ok := ctx.Value(RoleKey).(string); ok {
		return role
	}
	return ""
}

// GetStreamSessionIDFromContext extracts the gateway stream session id from context.
func GetStreamSessionIDFromContext(ctx context.Context) string {
	if streamSessionID, ok := ctx.Value(StreamSessionKey).(string); ok {
		return streamSessionID
	}
	return ""
}

// SetUserContext adds user ID and role to context
func SetUserContext(ctx context.Context, userID, role string) context.Context {
	ctx = context.WithValue(ctx, UserIDKey, userID)
	ctx = context.WithValue(ctx, RoleKey, role)
	return ctx
}

// SetStreamSessionContext stores the gateway-stamped stream session id in context.
func SetStreamSessionContext(ctx context.Context, streamSessionID string) context.Context {
	if streamSessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, StreamSessionKey, streamSessionID)
}

// RequireRoles creates an interceptor that requires the user to have one of the specified roles
func RequireRoles(allowedRoles ...string) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			role := GetRoleFromContext(ctx)

			// Check if user has one of the allowed roles
			if !slices.Contains(allowedRoles, role) {
				return nil, connect.NewError(
					connect.CodePermissionDenied,
					&PermissionDeniedError{
						Message:       "insufficient permissions",
						RequiredRoles: allowedRoles,
						CurrentRole:   role,
					},
				)
			}

			return next(ctx, req)
		}
	}
}

// RequireAdmin is a convenience function for admin-only endpoints
func RequireAdmin() connect.UnaryInterceptorFunc {
	return RequireRoles(models.RoleAdmin, models.RoleSuperAdmin)
}

// RequireSuperAdmin is a convenience function for super-admin-only endpoints
func RequireSuperAdmin() connect.UnaryInterceptorFunc {
	return RequireRoles(models.RoleSuperAdmin)
}

// CanModifyUser checks if the requester can modify the target user
// Rules:
// - Users can only modify themselves
// - Admins can modify users but not other admins or super_admins
// - Super admins can modify anyone
func CanModifyUser(requesterRole string, requesterID string, targetID string, targetRole string) bool {
	// Self-modification is always allowed
	if requesterID == targetID {
		return true
	}

	requesterLevel := models.RoleHierarchy(requesterRole)
	targetLevel := models.RoleHierarchy(targetRole)

	// Can only modify users with lower role hierarchy
	return requesterLevel > targetLevel
}

// CanDeleteUser checks if the requester can delete the target user
// Rules:
// - Users cannot delete anyone
// - Admins can delete regular users only
// - Super admins can delete anyone except themselves
func CanDeleteUser(requesterRole string, requesterID string, targetID string, targetRole string) bool {
	// Cannot delete self
	if requesterID == targetID {
		return false
	}

	// Only admins and super_admins can delete
	if requesterRole != models.RoleAdmin && requesterRole != models.RoleSuperAdmin {
		return false
	}

	requesterLevel := models.RoleHierarchy(requesterRole)
	targetLevel := models.RoleHierarchy(targetRole)

	// Can only delete users with lower role hierarchy
	return requesterLevel > targetLevel
}

// CanChangeRole checks if the requester can change a user's role
// Rules:
// - Only super_admins can change roles
// - Cannot change own role
// - Cannot promote to super_admin (must be done via database)
func CanChangeRole(requesterRole string, requesterID string, targetID string, newRole string) bool {
	// Only super_admins can change roles
	if requesterRole != models.RoleSuperAdmin {
		return false
	}

	// Cannot change own role
	if requesterID == targetID {
		return false
	}

	// Cannot promote to super_admin (security measure)
	if newRole == models.RoleSuperAdmin {
		return false
	}

	return models.IsValidRole(newRole)
}

// PermissionDeniedError provides detailed permission denied error info
type PermissionDeniedError struct {
	Message       string
	RequiredRoles []string
	CurrentRole   string
}

func (e *PermissionDeniedError) Error() string {
	return e.Message
}
