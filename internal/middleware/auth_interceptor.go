package middleware

import (
	"context"
	"errors"
	"net/http"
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
	HeaderStreamSession = "X-Stream-Session-ID"
)

// Headers for service-to-service communication
const (
	HeaderServiceName = "X-Service-Name" // Name of the calling service
)

// Headers for client information (set by gateway)
const (
	HeaderClientIP = "X-Client-IP" // Real client IP address (set by gateway after proper extraction)
)

type AuthInterceptor struct {
	cfg *config.Config
}

// NewAuthInterceptor creates a Connect interceptor that validates
// authentication headers from the gateway for protected endpoints.
// All endpoints are protected by default unless explicitly listed as public in config.
// Also enforces role-based access control for admin endpoints.
func NewAuthInterceptor(cfg *config.Config) connect.Interceptor {
	return &AuthInterceptor{cfg: cfg}
}

func (i *AuthInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		nextCtx, err := i.authorizeUnary(ctx, req.Spec().Procedure, req.Header())
		if err != nil {
			return nil, err
		}
		return next(nextCtx, req)
	}
}

func (i *AuthInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i *AuthInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		nextCtx, err := i.authorizeStreaming(ctx, conn.Spec().Procedure, conn.RequestHeader())
		if err != nil {
			return err
		}
		return next(nextCtx, conn)
	}
}

func (i *AuthInterceptor) authorizeUnary(ctx context.Context, procedure string, header http.Header) (context.Context, error) {
	return i.authorize(ctx, procedure, header.Get)
}

func (i *AuthInterceptor) authorizeStreaming(ctx context.Context, procedure string, header http.Header) (context.Context, error) {
	return i.authorize(ctx, procedure, header.Get)
}

func (i *AuthInterceptor) authorize(ctx context.Context, procedure string, headerGet func(string) string) (context.Context, error) {
	// Check if this is a public endpoint (from config)
	if i.cfg.Service.PublicEndpoints[procedure] {
		return ctx, nil
	}

	// Check if this is an internal-only endpoint (service-to-service only)
	if i.cfg.Service.InternalEndpoints[procedure] {
		serviceName := headerGet(HeaderServiceName)
		if serviceName == "" {
			return nil, connect.NewError(
				connect.CodePermissionDenied,
				errors.New("internal endpoint - service header required"),
			)
		}

		userID := headerGet(HeaderUserID)
		authenticated := headerGet(HeaderAuthenticated)
		if userID != "" || authenticated != "" {
			return nil, connect.NewError(
				connect.CodePermissionDenied,
				errors.New("internal endpoint - cannot be accessed via gateway"),
			)
		}

		return ctx, nil
	}

	userID := headerGet(HeaderUserID)
	if userID == "" {
		return nil, connect.NewError(
			connect.CodeUnauthenticated,
			errors.New("authentication required"),
		)
	}

	authenticated := headerGet(HeaderAuthenticated)
	if authenticated != "true" {
		return nil, connect.NewError(
			connect.CodeUnauthenticated,
			errors.New("authentication required"),
		)
	}

	role := headerGet(HeaderUserRole)
	if role == "" || !models.IsValidRole(role) {
		role = models.RoleUser
	}

	if requiredRoles, isAdminEndpoint := i.cfg.Service.AdminEndpoints[procedure]; isAdminEndpoint {
		if !slices.Contains(requiredRoles, role) {
			return nil, connect.NewError(
				connect.CodePermissionDenied,
				errors.New("insufficient permissions: admin access required"),
			)
		}
	}

	ctx = contextutil.WithUserID(ctx, userID)
	ctx = SetUserContext(ctx, userID, role)

	username := headerGet(HeaderUserUsername)
	if username != "" {
		ctx = contextutil.WithUserUsername(ctx, username)
	}

	clientIP := headerGet(HeaderClientIP)
	if clientIP != "" {
		ctx = contextutil.WithClientIP(ctx, clientIP)
	}
	ctx = SetStreamSessionContext(ctx, headerGet(HeaderStreamSession))

	return ctx, nil
}

// IsPublicEndpoint checks if an endpoint is public (doesn't require auth)
func IsPublicEndpoint(cfg *config.Config, procedure string) bool {
	return cfg.Service.PublicEndpoints[procedure]
}
