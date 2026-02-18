package password

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate_MinLength(t *testing.T) {
	cfg := &ValidationConfig{MinLength: 8, RequireUppercase: false, RequireLowercase: false, RequireNumber: false, RequireSpecial: false}
	err := Validate("short", cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "8")
}

func TestValidate_Uppercase(t *testing.T) {
	cfg := &ValidationConfig{MinLength: 6, RequireUppercase: true, RequireLowercase: false, RequireNumber: false, RequireSpecial: false}
	err := Validate("alllower", cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uppercase")
}

func TestValidate_Lowercase(t *testing.T) {
	cfg := &ValidationConfig{MinLength: 6, RequireUppercase: false, RequireLowercase: true, RequireNumber: false, RequireSpecial: false}
	err := Validate("ALLUPPER", cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "lowercase")
}

func TestValidate_Number(t *testing.T) {
	cfg := &ValidationConfig{MinLength: 6, RequireUppercase: false, RequireLowercase: false, RequireNumber: true, RequireSpecial: false}
	err := Validate("NoNumbers", cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "number")
}

func TestValidate_Special(t *testing.T) {
	cfg := &ValidationConfig{MinLength: 6, RequireUppercase: false, RequireLowercase: false, RequireNumber: false, RequireSpecial: true}
	err := Validate("NoSpecial1", cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "special")
}

func TestValidate_NilConfigUsesDefaults(t *testing.T) {
	err := Validate("short", nil)
	require.Error(t, err)
	// Default min length is 12
	assert.Contains(t, err.Error(), "12")
}

func TestValidate_Success(t *testing.T) {
	cfg := DefaultValidationConfig()
	err := Validate("ValidP@ssw0rd!", cfg)
	assert.NoError(t, err)
}

func TestHash_ReturnsNonEmpty(t *testing.T) {
	hash, err := Hash("myPassword123!")
	require.NoError(t, err)
	assert.NotEmpty(t, hash)
	assert.Len(t, hash, 60) // bcrypt hash length
}

func TestHash_DifferentInputsDifferentHashes(t *testing.T) {
	h1, err := Hash("password1")
	require.NoError(t, err)
	h2, err := Hash("password2")
	require.NoError(t, err)
	assert.NotEqual(t, h1, h2)
}

func TestVerify_Matches(t *testing.T) {
	plain := "TestP@ssw0rd"
	hash, err := Hash(plain)
	require.NoError(t, err)
	assert.True(t, Verify(plain, hash))
}

func TestVerify_DoesNotMatch(t *testing.T) {
	hash, _ := Hash("correct")
	assert.False(t, Verify("wrong", hash))
}

func TestVerify_InvalidHash(t *testing.T) {
	assert.False(t, Verify("password", "not-a-valid-bcrypt-hash"))
}

func TestValidationError_ImplementsError(t *testing.T) {
	ve := &ValidationError{Field: "password", Message: "too short"}
	assert.Equal(t, "too short", ve.Error())
}
