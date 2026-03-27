package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	jobv1 "git.xsenth.com/neosenth/vihi-gen-go/job/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/job/v1/jobv1connect"
	"github.com/google/uuid"
)

const serviceNameHeader = "X-Service-Name"

type JobClient struct {
	client jobv1connect.InternalJobServiceClient
}

func NewJobClient(baseURL string, timeout time.Duration) *JobClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	return &JobClient{
		client: jobv1connect.NewInternalJobServiceClient(httpClient, baseURL, connect.WithGRPC()),
	}
}

func (c *JobClient) CanBlockUsers(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, string, string, error) {
	req := connect.NewRequest(&jobv1.CanBlockUsersRequest{
		BlockerId: blockerID.String(),
		BlockedId: blockedID.String(),
	})
	req.Header().Set(serviceNameHeader, "user-service")
	resp, err := c.client.CanBlockUsers(ctx, req)
	if err != nil {
		return false, "", "", fmt.Errorf("internal job can block users: %w", err)
	}
	return resp.Msg.GetAllowed(), resp.Msg.GetReasonCode(), resp.Msg.GetMessage(), nil
}
