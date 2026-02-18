package models

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestIsValidRole(t *testing.T) {
	assert.True(t, IsValidRole(RoleUser))
	assert.True(t, IsValidRole(RoleAdmin))
	assert.True(t, IsValidRole(RoleSuperAdmin))
	assert.False(t, IsValidRole(""))
	assert.False(t, IsValidRole("moderator"))
	assert.False(t, IsValidRole("USER"))
}

func TestRoleHierarchy(t *testing.T) {
	assert.Equal(t, 3, RoleHierarchy(RoleSuperAdmin))
	assert.Equal(t, 2, RoleHierarchy(RoleAdmin))
	assert.Equal(t, 1, RoleHierarchy(RoleUser))
	assert.Equal(t, 0, RoleHierarchy(""))
	assert.Equal(t, 0, RoleHierarchy("invalid"))
}

func TestUser_IsBannedNow_NotBanned(t *testing.T) {
	u := &User{IsBanned: false}
	assert.False(t, u.IsBannedNow())
}

func TestUser_IsBannedNow_BannedPermanent(t *testing.T) {
	u := &User{IsBanned: true, BannedUntil: nil}
	assert.True(t, u.IsBannedNow())
}

func TestUser_IsBannedNow_BannedFutureExpiry(t *testing.T) {
	future := time.Now().Add(24 * time.Hour)
	u := &User{IsBanned: true, BannedUntil: &future}
	assert.True(t, u.IsBannedNow())
}

func TestUser_IsBannedNow_BannedExpired(t *testing.T) {
	past := time.Now().Add(-1 * time.Hour)
	u := &User{IsBanned: true, BannedUntil: &past}
	assert.False(t, u.IsBannedNow())
}

func TestUser_HasGoogleLinked_NoGoogle(t *testing.T) {
	u := &User{GoogleID: nil}
	assert.False(t, u.HasGoogleLinked())
	empty := ""
	u.GoogleID = &empty
	assert.False(t, u.HasGoogleLinked())
}

func TestUser_HasGoogleLinked_HasGoogle(t *testing.T) {
	id := "google-123"
	u := &User{GoogleID: &id}
	assert.True(t, u.HasGoogleLinked())
}
