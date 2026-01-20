package middleware

import (
	"context"
	"errors"
	"fmt"

	"vihi-user-service/internal/config"
	"vihi-user-service/pkg/ratelimit"

	"connectrpc.com/connect"
)

// NewRateLimitInterceptor creates a Connect interceptor for functional rate limiting
func NewRateLimitInterceptor(limiter *ratelimit.Limiter, cfg *config.Config) connect.UnaryInterceptorFunc {
	interceptor := func(next connect.UnaryFunc) connect.UnaryFunc {
		return connect.UnaryFunc(func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			procedure := req.Spec().Procedure
			rlConfig, exists := cfg.Service.RateLimits[procedure]
			if !exists {
				return next(ctx, req)
			}

			// Extract rate limit key from the request
			key := extractRateLimitKey(req)
			if key == "" {
				return next(ctx, req)
			}

			// Add procedure to key to make it specific to the action
			fullKey := fmt.Sprintf("%s:%s", procedure, key)

			allowed, err := limiter.Allow(ctx, fullKey, rlConfig.Limit, rlConfig.Window)
			if err != nil {
				return next(ctx, req)
			}

			if !allowed {
				return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("rate limit exceeded"))
			}

			return next(ctx, req)
		})
	}
	return connect.UnaryInterceptorFunc(interceptor)
}

// extractRateLimitKey tries to find a unique identifier in the request message
func extractRateLimitKey(req connect.AnyRequest) string {
	type emailIdentifier interface {
		GetEmail() string
	}
	if msg, ok := req.Any().(emailIdentifier); ok {
		if email := msg.GetEmail(); email != "" {
			return email
		}
	}

	type phoneIdentifier interface {
		GetPhone() string
	}
	if msg, ok := req.Any().(phoneIdentifier); ok {
		if phone := msg.GetPhone(); phone != "" {
			return phone
		}
	}

	type userIdentifier interface {
		GetUserId() string
	}
	if msg, ok := req.Any().(userIdentifier); ok {
		if id := msg.GetUserId(); id != "" {
			return id
		}
	}

	type idIdentifier interface {
		GetId() string
	}
	if msg, ok := req.Any().(idIdentifier); ok {
		if id := msg.GetId(); id != "" {
			return id
		}
	}

	return ""
}
