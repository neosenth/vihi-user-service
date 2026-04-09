package middleware

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	"vihi-user-service/internal/config"
)

func TestAuthorizeStreamingStoresStreamSessionIDInContext(t *testing.T) {
	interceptor := &AuthInterceptor{
		cfg: &config.Config{
			Service: config.ServiceConfig{
				PublicEndpoints:   map[string]bool{},
				AdminEndpoints:    map[string][]string{},
				InternalEndpoints: map[string]bool{},
			},
		},
	}

	headers := make(http.Header)
	headers.Set(HeaderUserID, "user-123")
	headers.Set(HeaderAuthenticated, "true")
	headers.Set(HeaderStreamSession, "stream-abc")

	ctx, err := interceptor.authorizeStreaming(
		context.Background(),
		"/user.v1.UserService/PresenceStream",
		headers,
	)
	if err != nil {
		t.Fatalf("authorizeStreaming returned error: %v", err)
	}

	if got := GetStreamSessionIDFromContext(ctx); got != "stream-abc" {
		t.Fatalf("expected stream session id to be stored in context, got %q", got)
	}
}

func TestAuthorizeUnary_RejectsInternalEndpointWithoutServiceHeader(t *testing.T) {
	interceptor := &AuthInterceptor{
		cfg: &config.Config{
			Service: config.ServiceConfig{
				PublicEndpoints: map[string]bool{},
				AdminEndpoints:  map[string][]string{},
				InternalEndpoints: map[string]bool{
					"/user.v1.InternalUserService/GetFeedDiscoverySettings": true,
				},
			},
		},
	}

	_, err := interceptor.authorizeUnary(
		context.Background(),
		"/user.v1.InternalUserService/GetFeedDiscoverySettings",
		make(http.Header),
	)
	if err == nil {
		t.Fatal("expected missing service header to be rejected")
	}
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", connect.CodeOf(err))
	}
}

func TestAuthorizeUnary_RejectsGatewayHeadersOnInternalEndpoint(t *testing.T) {
	interceptor := &AuthInterceptor{
		cfg: &config.Config{
			Service: config.ServiceConfig{
				PublicEndpoints: map[string]bool{},
				AdminEndpoints:  map[string][]string{},
				InternalEndpoints: map[string]bool{
					"/user.v1.InternalUserService/GetFeedDiscoverySettings": true,
				},
			},
		},
	}

	headers := make(http.Header)
	headers.Set(HeaderServiceName, "feed-service")
	headers.Set(HeaderUserID, "viewer-1")
	headers.Set(HeaderAuthenticated, "true")

	_, err := interceptor.authorizeUnary(
		context.Background(),
		"/user.v1.InternalUserService/GetFeedDiscoverySettings",
		headers,
	)
	if err == nil {
		t.Fatal("expected gateway-authenticated access to internal endpoint to be rejected")
	}
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", connect.CodeOf(err))
	}
}
