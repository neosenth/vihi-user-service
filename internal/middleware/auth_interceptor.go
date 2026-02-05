package middleware

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/contextutil"
)

// Headers set by the gateway after JWT validation
const (
	HeaderUserID        = "X-User-ID"
	HeaderUserUsername  = "X-User-Username"
	HeaderUserRole      = "X-User-Role"
	HeaderAuthenticated = "X-Authenticated"
)

// Headers for service-to-service communication
const (
	HeaderServiceName = "X-Service-Name" // Name of the calling service
)

// Headers for client information (set by gateway)
const (
	HeaderClientIP = "X-Client-IP" // Real client IP address (set by gateway after proper extraction)
)

// NewAuthInterceptor creates a Connect interceptor that validates
// authentication headers from the gateway for protected endpoints.
// All endpoints are protected by default unless explicitly listed as public in config.
// Also enforces role-based access control for admin endpoints.
func NewAuthInterceptor(cfg *config.Config) connect.UnaryInterceptorFunc {
	interceptor := func(next connect.UnaryFunc) connect.UnaryFunc {
		return connect.UnaryFunc(func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			procedure := req.Spec().Procedure

			// Check if this is a public endpoint (from config)
			if cfg.Service.PublicEndpoints[procedure] {
				// Public endpoint - allow through without auth
				return next(ctx, req)
			}

			// Check if this is an internal-only endpoint (service-to-service only)
			if cfg.Service.InternalEndpoints[procedure] {
				// Internal endpoint - validate service header
				serviceName := req.Header().Get(HeaderServiceName)
				if serviceName == "" {
					return nil, connect.NewError(
						connect.CodePermissionDenied,
						errors.New("internal endpoint - service header required"),
					)
				}

				// Block if request has gateway auth headers (means it came via gateway routing)
				// Gateway auth headers indicate the request was routed through the gateway
				// Internal endpoints should only be accessible via direct service-to-service calls
				userID := req.Header().Get(HeaderUserID)
				authenticated := req.Header().Get(HeaderAuthenticated)
				if userID != "" || authenticated != "" {
					return nil, connect.NewError(
						connect.CodePermissionDenied,
						errors.New("internal endpoint - cannot be accessed via gateway"),
					)
				}

				// Internal endpoint - skip user authentication
				// Service-to-service calls don't need user context
				return next(ctx, req)
			}

			// All other endpoints require user authentication via gateway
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

			// Get user role from gateway header (defaults to "user" if not set)
			role := req.Header().Get(HeaderUserRole)
			if role == "" || !models.IsValidRole(role) {
				role = models.RoleUser
			}

			// Check role-based access for admin endpoints
			if requiredRoles, isAdminEndpoint := cfg.Service.AdminEndpoints[procedure]; isAdminEndpoint {
				if !slices.Contains(requiredRoles, role) {
					return nil, connect.NewError(
						connect.CodePermissionDenied,
						errors.New("insufficient permissions: admin access required"),
					)
				}
			}

			// Add user ID to context for use in handlers
			ctx = contextutil.WithUserID(ctx, userID)

			// Add role to context for use in handlers
			ctx = SetUserContext(ctx, userID, role)

			// Add username to context if provided
			username := req.Header().Get(HeaderUserUsername)
			if username != "" {
				ctx = contextutil.WithUserUsername(ctx, username)
			}

			// Add client IP to context if provided by gateway
			clientIP := req.Header().Get(HeaderClientIP)
			if clientIP != "" {
				ctx = contextutil.WithClientIP(ctx, clientIP)
			}

			return next(ctx, req)
		})
	}
	return connect.UnaryInterceptorFunc(interceptor)
}

// IsPublicEndpoint checks if an endpoint is public (doesn't require auth)
func IsPublicEndpoint(cfg *config.Config, procedure string) bool {
	return cfg.Service.PublicEndpoints[procedure]
}
