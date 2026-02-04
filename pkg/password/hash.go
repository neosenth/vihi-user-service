package password

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/crypto/bcrypt"
)

// ValidationError contains details about password validation failures
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

// ValidationConfig holds password validation requirements
type ValidationConfig struct {
	MinLength        int
	RequireUppercase bool
	RequireLowercase bool
	RequireNumber    bool
	RequireSpecial   bool
}

// DefaultValidationConfig returns sensible defaults for password validation
func DefaultValidationConfig() *ValidationConfig {
	return &ValidationConfig{
		MinLength:        12,
		RequireUppercase: true,
		RequireLowercase: true,
		RequireNumber:    true,
		RequireSpecial:   true,
	}
}

// Validate checks if a password meets the configured requirements
func Validate(password string, config *ValidationConfig) error {
	if config == nil {
		config = DefaultValidationConfig()
	}

	var errors []string

	if len(password) < config.MinLength {
		errors = append(errors, fmt.Sprintf("must be at least %d characters", config.MinLength))
	}

	var hasUpper, hasLower, hasNumber, hasSpecial bool
	for _, char := range password {
		switch {
		case unicode.IsUpper(char):
			hasUpper = true
		case unicode.IsLower(char):
			hasLower = true
		case unicode.IsNumber(char):
			hasNumber = true
		case unicode.IsPunct(char) || unicode.IsSymbol(char):
			hasSpecial = true
		}
	}

	if config.RequireUppercase && !hasUpper {
		errors = append(errors, "must contain at least one uppercase letter")
	}
	if config.RequireLowercase && !hasLower {
		errors = append(errors, "must contain at least one lowercase letter")
	}
	if config.RequireNumber && !hasNumber {
		errors = append(errors, "must contain at least one number")
	}
	if config.RequireSpecial && !hasSpecial {
		errors = append(errors, "must contain at least one special character")
	}

	if len(errors) > 0 {
		return &ValidationError{
			Field:   "password",
			Message: "Password " + strings.Join(errors, ", "),
		}
	}

	return nil
}

// Hash creates a bcrypt hash of the password
func Hash(password string) (string, error) {
	// Use bcrypt cost of 12 for better security (default is 10)
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(bytes), err
}

// Verify checks if a password matches a hash
func Verify(password, hash string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

