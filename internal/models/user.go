package models

import (
	"time"

	"github.com/google/uuid"
)

type User struct {
	ID                  uuid.UUID  `db:"id"`
	Username            string     `db:"username"`
	Email               *string    `db:"email"` // Nullable for phone-only users
	Phone               *string    `db:"phone"`
	PasswordHash        *string    `db:"password_hash"` // Nullable for phone-only users
	EmailVerified       bool       `db:"email_verified"`
	PhoneVerified       bool       `db:"phone_verified"`
	AvatarURL           *string    `db:"avatar_url"`
	Bio                 *string    `db:"bio"`
	FirstName           *string    `db:"first_name"`
	LastName            *string    `db:"last_name"`
	Gender              *string    `db:"gender"` // 'male', 'female', 'other', 'prefer_not_to_say'
	DateOfBirth         *time.Time `db:"date_of_birth"`
	Country             *string    `db:"country"`
	AuthProvider        string     `db:"auth_provider"` // 'local', 'phone', 'google'
	GoogleID            *string    `db:"google_id"`
	LastUsernameChange  *time.Time `db:"last_username_change"`
	UsernameChangeCount int        `db:"username_change_count"`
	CreatedAt           time.Time  `db:"created_at"`
	UpdatedAt           time.Time  `db:"updated_at"`
}

type Session struct {
	ID           uuid.UUID `db:"id"`
	UserID       uuid.UUID `db:"user_id"`
	Token        string    `db:"token"`
	RefreshToken string    `db:"refresh_token"`
	ExpiresAt    time.Time `db:"expires_at"`
	DeviceID     *string   `db:"device_id"`
	DeviceName   *string   `db:"device_name"`
	IPAddress    *string   `db:"ip_address"`
	UserAgent    *string   `db:"user_agent"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
}

type Follow struct {
	FollowerID  uuid.UUID `db:"follower_id"`
	FollowingID uuid.UUID `db:"following_id"`
	CreatedAt   time.Time `db:"created_at"`
}

type OTP struct {
	ID         uuid.UUID  `db:"id"`
	UserID     uuid.UUID  `db:"user_id"`
	Code       string     `db:"code"`
	Type       string     `db:"type"`
	Channel    string     `db:"channel"`
	ExpiresAt  time.Time  `db:"expires_at"`
	VerifiedAt *time.Time `db:"verified_at"`
	CreatedAt  time.Time  `db:"created_at"`
}

// PhoneLoginOTP is for phone-based login (not tied to a user initially)
type PhoneLoginOTP struct {
	ID         uuid.UUID  `db:"id"`
	Phone      string     `db:"phone"`
	Code       string     `db:"code"`
	Attempts   int        `db:"attempts"`
	ExpiresAt  time.Time  `db:"expires_at"`
	VerifiedAt *time.Time `db:"verified_at"`
	LastSentAt time.Time  `db:"last_sent_at"` // Tracks when OTP was last sent (for cooldown)
	CreatedAt  time.Time  `db:"created_at"`
}
