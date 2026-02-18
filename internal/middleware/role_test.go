package middleware

import (
	"context"
	"testing"

	"vihi-user-service/internal/models"

	"github.com/stretchr/testify/assert"
)

func TestGetUserIDFromContext_Empty(t *testing.T) {
	ctx := context.Background()
	assert.Empty(t, GetUserIDFromContext(ctx))
}

func TestGetRoleFromContext_Empty(t *testing.T) {
	ctx := context.Background()
	assert.Empty(t, GetRoleFromContext(ctx))
}

func TestSetUserContext_GetUserIDAndRole(t *testing.T) {
	ctx := context.Background()
	ctx = SetUserContext(ctx, "user-uuid-123", models.RoleAdmin)
	assert.Equal(t, "user-uuid-123", GetUserIDFromContext(ctx))
	assert.Equal(t, models.RoleAdmin, GetRoleFromContext(ctx))
}

func TestCanModifyUser_SelfAlwaysAllowed(t *testing.T) {
	uid := "same-uuid"
	assert.True(t, CanModifyUser(models.RoleUser, uid, uid, models.RoleUser))
	assert.True(t, CanModifyUser(models.RoleAdmin, uid, uid, models.RoleAdmin))
	assert.True(t, CanModifyUser(models.RoleSuperAdmin, uid, uid, models.RoleSuperAdmin))
}

func TestCanModifyUser_AdminCanModifyUser(t *testing.T) {
	assert.True(t, CanModifyUser(models.RoleAdmin, "admin-id", "user-id", models.RoleUser))
}

func TestCanModifyUser_AdminCannotModifyAdmin(t *testing.T) {
	assert.False(t, CanModifyUser(models.RoleAdmin, "admin1-id", "admin2-id", models.RoleAdmin))
}

func TestCanModifyUser_AdminCannotModifySuperAdmin(t *testing.T) {
	assert.False(t, CanModifyUser(models.RoleAdmin, "admin-id", "sa-id", models.RoleSuperAdmin))
}

func TestCanModifyUser_SuperAdminCanModifyAnyone(t *testing.T) {
	assert.True(t, CanModifyUser(models.RoleSuperAdmin, "sa-id", "user-id", models.RoleUser))
	assert.True(t, CanModifyUser(models.RoleSuperAdmin, "sa-id", "admin-id", models.RoleAdmin))
}

func TestCanModifyUser_UserCannotModifyOther(t *testing.T) {
	assert.False(t, CanModifyUser(models.RoleUser, "user1-id", "user2-id", models.RoleUser))
}

func TestCanDeleteUser_CannotDeleteSelf(t *testing.T) {
	uid := "same-uuid"
	assert.False(t, CanDeleteUser(models.RoleUser, uid, uid, models.RoleUser))
	assert.False(t, CanDeleteUser(models.RoleAdmin, uid, uid, models.RoleAdmin))
	assert.False(t, CanDeleteUser(models.RoleSuperAdmin, uid, uid, models.RoleSuperAdmin))
}

func TestCanDeleteUser_UserCannotDeleteAnyone(t *testing.T) {
	assert.False(t, CanDeleteUser(models.RoleUser, "user1-id", "user2-id", models.RoleUser))
}

func TestCanDeleteUser_AdminCanDeleteUser(t *testing.T) {
	assert.True(t, CanDeleteUser(models.RoleAdmin, "admin-id", "user-id", models.RoleUser))
}

func TestCanDeleteUser_AdminCannotDeleteAdmin(t *testing.T) {
	assert.False(t, CanDeleteUser(models.RoleAdmin, "admin1-id", "admin2-id", models.RoleAdmin))
}

func TestCanDeleteUser_SuperAdminCanDeleteAdmin(t *testing.T) {
	assert.True(t, CanDeleteUser(models.RoleSuperAdmin, "sa-id", "admin-id", models.RoleAdmin))
}

func TestCanDeleteUser_SuperAdminCanDeleteUser(t *testing.T) {
	assert.True(t, CanDeleteUser(models.RoleSuperAdmin, "sa-id", "user-id", models.RoleUser))
}

func TestCanChangeRole_OnlySuperAdmin(t *testing.T) {
	assert.False(t, CanChangeRole(models.RoleUser, "u1", "u2", models.RoleAdmin))
	assert.False(t, CanChangeRole(models.RoleAdmin, "a1", "u1", models.RoleAdmin))
}

func TestCanChangeRole_CannotChangeOwnRole(t *testing.T) {
	assert.False(t, CanChangeRole(models.RoleSuperAdmin, "sa-id", "sa-id", models.RoleAdmin))
}

func TestCanChangeRole_CannotPromoteToSuperAdmin(t *testing.T) {
	assert.False(t, CanChangeRole(models.RoleSuperAdmin, "sa-id", "admin-id", models.RoleSuperAdmin))
}

func TestCanChangeRole_SuperAdminCanSetUserToAdmin(t *testing.T) {
	assert.True(t, CanChangeRole(models.RoleSuperAdmin, "sa-id", "user-id", models.RoleAdmin))
}

func TestCanChangeRole_SuperAdminCanSetAdminToUser(t *testing.T) {
	assert.True(t, CanChangeRole(models.RoleSuperAdmin, "sa-id", "admin-id", models.RoleUser))
}

func TestPermissionDeniedError_Error(t *testing.T) {
	e := &PermissionDeniedError{Message: "insufficient permissions"}
	assert.Equal(t, "insufficient permissions", e.Error())
}
