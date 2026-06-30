package client

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect"
	verificationv1 "git.xsenth.com/neosenth/vihi-gen-go/verification/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/verification/v1/verificationv1connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/service"
)

// VerificationClient reads a user's identity-verification summary from
// verification-service's InternalVerificationService to gate becoming a provider.
// It implements service.VerificationSummaryResolver.
type VerificationClient struct {
	serviceName string
	timeout     time.Duration
	client      verificationv1connect.InternalVerificationServiceClient
}

// NewVerificationClient builds a client against verification-service's base URL,
// decorating requests with X-Service-Name so the internal endpoint accepts them.
func NewVerificationClient(baseURL, serviceName string, timeout time.Duration) *VerificationClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &VerificationClient{
		serviceName: serviceName,
		timeout:     timeout,
		client:      verificationv1connect.NewInternalVerificationServiceClient(http.DefaultClient, baseURL),
	}
}

var _ service.VerificationSummaryResolver = (*VerificationClient)(nil)

// GetUserVerificationSummary returns whether the user's selfie + Aadhaar checks
// have both passed (VERIFICATION_STATUS_VERIFIED).
func (c *VerificationClient) GetUserVerificationSummary(ctx context.Context, userID uuid.UUID) (*service.VerificationSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req := connect.NewRequest(&verificationv1.GetUserVerificationSummaryRequest{UserId: userID.String()})
	req.Header().Set("X-Service-Name", c.serviceName)
	resp, err := c.client.GetUserVerificationSummary(ctx, req)
	if err != nil {
		return nil, err
	}
	s := resp.Msg.GetSummary()
	verified := func(st verificationv1.VerificationStatus) bool {
		return st == verificationv1.VerificationStatus_VERIFICATION_STATUS_VERIFIED
	}
	return &service.VerificationSummary{
		SelfieVerified:       verified(s.GetSelfieStatus()),
		GovernmentIDVerified: verified(s.GetGovernmentIdStatus()),
	}, nil
}
