package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	gigv1 "git.xsenth.com/neosenth/vihi-gen-go/gig/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/gig/v1/gigv1connect"
	"github.com/google/uuid"
)

const serviceNameHeader = "X-Service-Name"

type GigClient struct {
	client gigv1connect.InternalGigServiceClient
}

func NewGigClient(baseURL string, timeout time.Duration) *GigClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	return &GigClient{
		client: gigv1connect.NewInternalGigServiceClient(httpClient, baseURL, connect.WithGRPC()),
	}
}

func (c *GigClient) CanBlockUsers(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, string, string, error) {
	req := connect.NewRequest(&gigv1.CanBlockUsersRequest{
		BlockerId: blockerID.String(),
		BlockedId: blockedID.String(),
	})
	req.Header().Set(serviceNameHeader, "user-service")
	resp, err := c.client.CanBlockUsers(ctx, req)
	if err != nil {
		return false, "", "", fmt.Errorf("internal gig can block users: %w", err)
	}
	return resp.Msg.GetAllowed(), resp.Msg.GetReasonCode(), resp.Msg.GetMessage(), nil
}
