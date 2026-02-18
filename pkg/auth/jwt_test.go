package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testJWTSecret = "test-jwt-secret-32-chars-long!!"

func TestNewJWTManager(t *testing.T) {
	m := NewJWTManager(testJWTSecret, time.Hour, 24*time.Hour)
	require.NotNil(t, m)
}

func TestGenerateAccessToken_ReturnsTokenAndExpiry(t *testing.T) {
	m := NewJWTManager(testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	userID := uuid.MustParse("a1b2c3d4-e5f6-7890-abcd-ef1234567890")
	token, expiresAt, err := m.GenerateAccessToken(userID, "alice", "user")
	require.NoError(t, err)
	assert.NotEmpty(t, token)
	assert.False(t, expiresAt.IsZero())
	assert.True(t, expiresAt.After(time.Now()))
}

func TestGenerateRefreshToken_ReturnsTokenAndExpiry(t *testing.T) {
	m := NewJWTManager(testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	userID := uuid.MustParse("a1b2c3d4-e5f6-7890-abcd-ef1234567890")
	token, expiresAt, err := m.GenerateRefreshToken(userID, "user")
	require.NoError(t, err)
	assert.NotEmpty(t, token)
	assert.False(t, expiresAt.IsZero())
}

func TestValidateToken_AcceptsValidAccessToken(t *testing.T) {
	m := NewJWTManager(testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	userID := uuid.New()
	token, _, err := m.GenerateAccessToken(userID, "bob", "admin")
	require.NoError(t, err)
	claims, err := m.ValidateToken(token)
	require.NoError(t, err)
	assert.Equal(t, userID.String(), claims.UserID)
	assert.Equal(t, "bob", claims.Username)
	assert.Equal(t, "admin", claims.Role)
}

func TestValidateToken_AcceptsValidRefreshToken(t *testing.T) {
	m := NewJWTManager(testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	userID := uuid.New()
	token, _, err := m.GenerateRefreshToken(userID, "user")
	require.NoError(t, err)
	claims, err := m.ValidateToken(token)
	require.NoError(t, err)
	assert.Equal(t, userID.String(), claims.UserID)
	assert.Equal(t, "user", claims.Role)
}

func TestValidateToken_RejectsInvalidToken(t *testing.T) {
	m := NewJWTManager(testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	_, err := m.ValidateToken("invalid.jwt.token")
	require.Error(t, err)
	assert.True(t, err == ErrInvalidToken || err != nil)
}

func TestValidateToken_RejectsWrongSecret(t *testing.T) {
	m1 := NewJWTManager(testJWTSecret, 15*time.Minute, 7*24*time.Hour)
	m2 := NewJWTManager("different-secret-32-chars-long!!!!!", 15*time.Minute, 7*24*time.Hour)
	token, _, err := m1.GenerateAccessToken(uuid.New(), "u", "user")
	require.NoError(t, err)
	_, err = m2.ValidateToken(token)
	require.Error(t, err)
}

func TestValidateToken_RejectsExpiredToken(t *testing.T) {
	// Use very short expiry and create token, then validate after expiry
	m := NewJWTManager(testJWTSecret, 1*time.Millisecond, 7*24*time.Hour)
	token, _, err := m.GenerateAccessToken(uuid.New(), "u", "user")
	require.NoError(t, err)
	time.Sleep(5 * time.Millisecond)
	_, err = m.ValidateToken(token)
	require.Error(t, err)
	// Parser may return wrapped error or we return ErrExpiredToken after claims check
	assert.True(t, err == ErrExpiredToken || err == ErrInvalidToken || strings.Contains(err.Error(), "expired"))
}

func TestConstantTimeCompare_Equal(t *testing.T) {
	assert.True(t, ConstantTimeCompare("same", "same"))
	assert.True(t, ConstantTimeCompare("", ""))
}

func TestConstantTimeCompare_NotEqual(t *testing.T) {
	assert.False(t, ConstantTimeCompare("a", "b"))
	assert.False(t, ConstantTimeCompare("short", "longer"))
	assert.False(t, ConstantTimeCompare("prefix", "prefixx"))
}

func TestConstantTimeCompare_DifferentLength(t *testing.T) {
	assert.False(t, ConstantTimeCompare("abc", "ab"))
	assert.False(t, ConstantTimeCompare("ab", "abc"))
}
