package middleware

import (
	"context"
	"net/http"
	"testing"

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
