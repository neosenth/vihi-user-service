package service

import (
	"context"

	"github.com/google/uuid"
)

// VerificationSummary is the subset of a user's identity-verification state that
// gates becoming a provider: whether the selfie liveness and the government-ID
// (Aadhaar) checks have both passed. Resolved over the wire from
// verification-service.
type VerificationSummary struct {
	SelfieVerified       bool
	GovernmentIDVerified bool
}

// FullyVerified reports whether both required identity checks have passed.
func (v *VerificationSummary) FullyVerified() bool {
	return v != nil && v.SelfieVerified && v.GovernmentIDVerified
}

// VerificationSummaryResolver reads a user's identity-verification summary.
// Implemented by the verification-service client. Becoming a provider is a trust
// gate, so — unlike the advisory catalog resolver — a nil resolver or a lookup
// error fails the submit CLOSED (the caller surfaces a retry), never open.
type VerificationSummaryResolver interface {
	GetUserVerificationSummary(ctx context.Context, userID uuid.UUID) (*VerificationSummary, error)
}

// SetVerificationResolver wires the verification-service resolver. Kept as a
// setter so existing NewUserService callers and tests don't need to change.
func (s *UserService) SetVerificationResolver(r VerificationSummaryResolver) {
	s.verificationResolver = r
}
