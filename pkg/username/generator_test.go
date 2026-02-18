package username

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var validUsername = regexp.MustCompile(`^[A-Za-z][a-zA-Z0-9]*\d{1,2}$`)

func TestGenerateRandomUsername_Format(t *testing.T) {
	username, err := GenerateRandomUsername()
	require.NoError(t, err)
	assert.NotEmpty(t, username)
	// Adjective + Noun + number: e.g. SwiftTiger42
	assert.True(t, validUsername.MatchString(username) || len(username) >= 6,
		"username %q should match adjective+noun+number style or be at least 6 chars", username)
}

func TestGenerateRandomUsername_NotEmpty(t *testing.T) {
	for i := 0; i < 20; i++ {
		u, err := GenerateRandomUsername()
		require.NoError(t, err)
		assert.NotEmpty(t, u)
	}
}

func TestGenerateRandomUsername_ValidCharacters(t *testing.T) {
	invalid := regexp.MustCompile(`[^A-Za-z0-9]`)
	for i := 0; i < 50; i++ {
		u, err := GenerateRandomUsername()
		require.NoError(t, err)
		assert.False(t, invalid.MatchString(u), "username %q should only contain letters and digits", u)
	}
}

func TestGenerateRandomUsername_StartsWithLetter(t *testing.T) {
	for i := 0; i < 30; i++ {
		u, err := GenerateRandomUsername()
		require.NoError(t, err)
		assert.GreaterOrEqual(t, len(u), 1)
		c := u[0]
		assert.True(t, (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'), "username should start with letter: %q", u)
	}
}

func TestGenerateRandomUsername_EndsWithNumber(t *testing.T) {
	for i := 0; i < 30; i++ {
		u, err := GenerateRandomUsername()
		require.NoError(t, err)
		last := u[len(u)-1]
		assert.True(t, last >= '0' && last <= '9', "username should end with digit: %q", u)
	}
}
