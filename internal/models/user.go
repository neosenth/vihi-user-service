package models

import (
	"time"

	"github.com/google/uuid"
)

// User roles for RBAC
const (
	RoleUser       = "user"        // Regular user - default role
	RoleAdmin      = "admin"       // Administrator - can manage users
	RoleSuperAdmin = "super_admin" // Super Admin - can manage admins
)

// IsValidRole checks if a role string is valid
func IsValidRole(role string) bool {
	return role == RoleUser || role == RoleAdmin || role == RoleSuperAdmin
}

// RoleHierarchy returns the hierarchy level of a role (higher = more permissions)
func RoleHierarchy(role string) int {
	switch role {
	case RoleSuperAdmin:
		return 3
	case RoleAdmin:
		return 2
	case RoleUser:
		return 1
	default:
		return 0
	}
}

type User struct {
	ID                  uuid.UUID  `db:"id"`
	Username            string     `db:"username"`
	Email               *string    `db:"email"`         // Nullable for phone-only users (only set after verification)
	Phone               *string    `db:"phone"`         // Nullable (only set after verification)
	PasswordHash        *string    `db:"password_hash"` // Nullable for phone-only/OAuth users
	Role                string     `db:"role"`          // 'user', 'admin', 'super_admin'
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
	// Ban fields
	IsBanned    bool       `db:"is_banned"`
	BannedUntil *time.Time `db:"banned_until"` // nil = permanent ban (if IsBanned)
	BanReason   *string    `db:"ban_reason"`
	BannedAt    *time.Time `db:"banned_at"`
	BannedBy    *uuid.UUID `db:"banned_by"`
	// Account deletion fields
	DeletionPending     bool       `db:"deletion_pending"`
	DeletionScheduledAt *time.Time `db:"deletion_scheduled_at"`
	DeletionRequestedAt *time.Time `db:"deletion_requested_at"`
	// Metadata fields
	Verified       bool  `db:"verified"`
	FollowerCount  int64 `db:"follower_count"`
	FollowingCount int64 `db:"following_count"`
	// Timestamps
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

type AccountDeletionJob struct {
	ID               uuid.UUID  `db:"id"`
	UserID           uuid.UUID  `db:"user_id"`
	Status           string     `db:"status"`
	ScheduledAt      time.Time  `db:"scheduled_at"`
	RequestedAt      time.Time  `db:"requested_at"`
	PurgeRequestedAt *time.Time `db:"purge_requested_at"`
	FinalizedAt      *time.Time `db:"finalized_at"`
	LastError        *string    `db:"last_error"`
	CreatedAt        time.Time  `db:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at"`
}

// IsBannedNow checks if the user is currently banned (considering ban expiry)
func (u *User) IsBannedNow() bool {
	if !u.IsBanned {
		return false
	}
	// If no expiry set, it's a permanent ban
	if u.BannedUntil == nil {
		return true
	}
	// Check if ban has expired
	return time.Now().Before(*u.BannedUntil)
}

// HasGoogleLinked returns true if user has a Google account linked
func (u *User) HasGoogleLinked() bool {
	return u.GoogleID != nil && *u.GoogleID != ""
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

type FollowRelationship struct {
	UserID        uuid.UUID
	IsFollowing   bool
	FollowsViewer bool
}

// UserBlock represents a user blocking another user
type UserBlock struct {
	ID        uuid.UUID `db:"id"`
	BlockerID uuid.UUID `db:"blocker_id"`
	BlockedID uuid.UUID `db:"blocked_id"`
	CreatedAt time.Time `db:"created_at"`
}

// OTP represents a one-time password for various verification flows
// Metadata field (JSONB) can store additional context like new_email, new_phone, etc.
type OTP struct {
	ID         uuid.UUID  `db:"id"`
	UserID     uuid.UUID  `db:"user_id"`
	Code       string     `db:"code"`
	Type       string     `db:"type"`     // e.g., 'email_verification', 'phone_verification', 'email_change', 'phone_change'
	Channel    string     `db:"channel"`  // 'email' or 'sms'
	Metadata   *string    `db:"metadata"` // JSONB for storing additional data (e.g., {"new_email": "..."})
	Attempts   int        `db:"attempts"`
	ExpiresAt  time.Time  `db:"expires_at"`
	VerifiedAt *time.Time `db:"verified_at"`
	LastSentAt time.Time  `db:"last_sent_at"` // Tracks when OTP was last sent (for cooldown)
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
