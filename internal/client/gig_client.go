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
	internalClient gigv1connect.InternalGigServiceClient
	publicClient   gigv1connect.GigServiceClient
}

func NewGigClient(baseURL string, timeout time.Duration) *GigClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	return &GigClient{
		internalClient: gigv1connect.NewInternalGigServiceClient(httpClient, baseURL, connect.WithGRPC()),
		publicClient:   gigv1connect.NewGigServiceClient(httpClient, baseURL, connect.WithGRPC()),
	}
}

func (c *GigClient) CanBlockUsers(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, string, string, error) {
	req := connect.NewRequest(&gigv1.CanBlockUsersRequest{
		BlockerId: blockerID.String(),
		BlockedId: blockedID.String(),
	})
	req.Header().Set(serviceNameHeader, "user-service")
	resp, err := c.internalClient.CanBlockUsers(ctx, req)
	if err != nil {
		return false, "", "", fmt.Errorf("internal gig can block users: %w", err)
	}
	return resp.Msg.GetAllowed(), resp.Msg.GetReasonCode(), resp.Msg.GetMessage(), nil
}

func (c *GigClient) GetUserRatingSummary(ctx context.Context, userID uuid.UUID) (*gigv1.UserRatingSummary, error) {
	req := connect.NewRequest(&gigv1.GetUserRatingSummaryRequest{
		UserId: userID.String(),
	})
	req.Header().Set(serviceNameHeader, "user-service")
	resp, err := c.publicClient.GetUserRatingSummary(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("gig get user rating summary: %w", err)
	}
	if resp.Msg == nil || resp.Msg.Summary == nil {
		return &gigv1.UserRatingSummary{UserId: userID.String()}, nil
	}
	return resp.Msg.Summary, nil
}

func (c *GigClient) GetUserGigSummary(ctx context.Context, userID uuid.UUID) (*gigv1.UserGigSummary, error) {
	req := connect.NewRequest(&gigv1.GetUserGigSummaryRequest{
		UserId: userID.String(),
	})
	req.Header().Set(serviceNameHeader, "user-service")
	resp, err := c.publicClient.GetUserGigSummary(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("gig get user gig summary: %w", err)
	}
	if resp.Msg == nil || resp.Msg.Summary == nil {
		return &gigv1.UserGigSummary{UserId: userID.String()}, nil
	}
	return resp.Msg.Summary, nil
}
