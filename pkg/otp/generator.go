package otp

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

func GenerateNumericOTP(length int) (string, error) {
	if length <= 0 || length > 10 {
		return "", fmt.Errorf("invalid OTP length: %d", length)
	}

	max := big.NewInt(0)
	max.Exp(big.NewInt(10), big.NewInt(int64(length)), nil)
	max.Sub(max, big.NewInt(1))

	num, err := rand.Int(rand.Reader, max)
	if err != nil {
		return "", err
	}

	format := fmt.Sprintf("%%0%dd", length)
	return fmt.Sprintf(format, num.Int64()), nil
}

