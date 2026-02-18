package otp

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateNumericOTP_Length6(t *testing.T) {
	code, err := GenerateNumericOTP(6)
	require.NoError(t, err)
	assert.Len(t, code, 6)
	digits := regexp.MustCompile(`^\d+$`)
	assert.True(t, digits.MatchString(code), "OTP should be numeric only: %q", code)
}

func TestGenerateNumericOTP_Length4(t *testing.T) {
	code, err := GenerateNumericOTP(4)
	require.NoError(t, err)
	assert.Len(t, code, 4)
}

func TestGenerateNumericOTP_InvalidLengthZero(t *testing.T) {
	_, err := GenerateNumericOTP(0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid OTP length")
}

func TestGenerateNumericOTP_InvalidLengthNegative(t *testing.T) {
	_, err := GenerateNumericOTP(-1)
	require.Error(t, err)
}

func TestGenerateNumericOTP_InvalidLengthTooLong(t *testing.T) {
	_, err := GenerateNumericOTP(11)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid OTP length")
}

func TestGenerateNumericOTP_Uniqueness(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		code, err := GenerateNumericOTP(6)
		require.NoError(t, err)
		// Not strictly unique but very unlikely to collide for 100 samples
		seen[code] = true
	}
	assert.GreaterOrEqual(t, len(seen), 90, "expected high uniqueness over 100 samples")
}
