// Package client holds user-service's outbound service-to-service clients.
package client

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect"
	bookingv1 "git.xsenth.com/neosenth/vihi-gen-go/booking/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/booking/v1/bookingv1connect"

	"vihi-user-service/internal/service"
)

// BookingCatalogClient resolves admin-curated catalog items from booking-service's
// InternalBookingService for provider-package price-cap validation. It implements
// service.CatalogItemResolver.
type BookingCatalogClient struct {
	serviceName string
	timeout     time.Duration
	client      bookingv1connect.InternalBookingServiceClient
}

// NewBookingCatalogClient builds a client against booking-service's base URL,
// decorating requests with X-Service-Name so the internal endpoint accepts them.
func NewBookingCatalogClient(baseURL, serviceName string, timeout time.Duration) *BookingCatalogClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &BookingCatalogClient{
		serviceName: serviceName,
		timeout:     timeout,
		client:      bookingv1connect.NewInternalBookingServiceClient(http.DefaultClient, baseURL),
	}
}

var _ service.CatalogItemResolver = (*BookingCatalogClient)(nil)

// GetCatalogItem fetches one catalog item by id (returns nil when not found).
func (c *BookingCatalogClient) GetCatalogItem(ctx context.Context, id string) (*service.CatalogItemCaps, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req := connect.NewRequest(&bookingv1.GetCatalogItemsRequest{Ids: []string{id}})
	req.Header().Set("X-Service-Name", c.serviceName)
	resp, err := c.client.GetCatalogItems(ctx, req)
	if err != nil {
		return nil, err
	}
	for _, it := range resp.Msg.GetItems() {
		if it.GetId() == id {
			return &service.CatalogItemCaps{
				ID:                     it.GetId(),
				Name:                   it.GetName(),
				MinPriceMinor:          it.GetMinPriceMinor(),
				MaxPriceMinor:          it.GetMaxPriceMinor(),
				DefaultDurationMinutes: it.GetDefaultDurationMinutes(),
				Active:                 it.GetActive(),
			}, nil
		}
	}
	return nil, nil
}
