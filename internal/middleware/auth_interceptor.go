package middleware

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"vihi-user-service/internal/config"
	"vihi-user-service/pkg/contextutil"
)

// Headers set by the gateway after JWT validation
const (
	HeaderUserID        = "X-User-ID"
	HeaderUserUsername  = "X-User-Username"
	HeaderAuthenticated = "X-Authenticated"
)

// NewAuthInterceptor creates a Connect interceptor that validates
// authentication headers from the gateway for protected endpoints.
// All endpoints are protected by default unless explicitly listed as public in config.
func NewAuthInterceptor(cfg *config.Config) connect.UnaryInterceptorFunc {
	interceptor := func(next connect.UnaryFunc) connect.UnaryFunc {
		return connect.UnaryFunc(func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			procedure := req.Spec().Procedure

			// Check if this is a public endpoint (from config)
			if cfg.PublicEndpoints[procedure] {
				// Public endpoint - allow through without auth
				return next(ctx, req)
			}

			// All other endpoints require authentication
			// Check for gateway auth headers
			userID := req.Header().Get(HeaderUserID)
			if userID == "" {
				return nil, connect.NewError(
					connect.CodeUnauthenticated,
					errors.New("authentication required"),
				)
			}

			// Check the authenticated flag set by gateway
			authenticated := req.Header().Get(HeaderAuthenticated)
			if authenticated != "true" {
				return nil, connect.NewError(
					connect.CodeUnauthenticated,
					errors.New("authentication required"),
				)
			}

			// Add user ID to context for use in handlers
			ctx = contextutil.WithUserID(ctx, userID)

			// Add username to context if provided
			username := req.Header().Get(HeaderUserUsername)
			if username != "" {
				ctx = contextutil.WithUserUsername(ctx, username)
			}

			return next(ctx, req)
		})
	}
	return connect.UnaryInterceptorFunc(interceptor)
}

// IsPublicEndpoint checks if an endpoint is public (doesn't require auth)
func IsPublicEndpoint(cfg *config.Config, procedure string) bool {
	return cfg.PublicEndpoints[procedure]
}
